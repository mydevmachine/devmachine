package commands

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/spf13/cobra"
)

func newHubGetCmd(opts *options) *cobra.Command {
	var hubURL string
	c := &cobra.Command{
		Use:   "get <path>",
		Short: "Call the hub's API with this device's key and print the answer",
		Long: "It signs the request with this device's key, so it needs no token: the device must be " +
			"trusted in " + auth.FileName + ". Without --hub it asks the hubs in " + hubFileName + " in turn, and the first that answers does.",
		Example: "  devmachine hub get /v1/machines\n  devmachine hub get /v1/sessions?workspace=alice",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			resp, err := signedGet(ctx, opts, hubURL, args[0])
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				return fmt.Errorf("reading the answer: %w", err)
			}
			cmd.Print(string(body))
			if resp.StatusCode >= 300 {
				return fmt.Errorf("the hub answered %s", resp.Status)
			}
			return nil
		},
	}
	c.Flags().StringVar(&hubURL, "hub", "", "the hub's URL")
	return c
}

func newHubEventsCmd(opts *options) *cobra.Command {
	var hubURL string
	var readings, ports, repos bool
	c := &cobra.Command{
		Use:   "events",
		Short: "Follow the hub's events, one JSON object per line, until stopped",
		Long: "Each line is {\"type\", \"data\"}: `machine` when a machine's sentinel goes online or " +
			"offline, `stats` with each beat. It opens with the state of every machine that has a " +
			"sentinel, and when the hub goes away it connects again and opens with that state again, " +
			"so a program reading it never has to ask what it missed. A line {\"type\": \"hub\", " +
			"\"data\": {\"connected\": false, \"error\"}} says the hub cannot be reached right now.\n\n" +
			"--machine-stats adds `machine_stats`, each machine's reading as it changes, and --ports adds " +
			"`port`, a port that opened or closed, and --git adds `git`, a repository that moved, from " +
			"the sentinels that send them.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := stopSignals(cmd.Context())
			defer stop()
			out := json.NewEncoder(cmd.OutOrStdout())
			wait := time.Second
			for {
				err := followEvents(ctx, opts, hubURL, eventsPath(readings, ports, repos), out)
				if ctx.Err() != nil {
					return nil
				}
				if errors.Is(err, errHubRefused) {
					return err
				}
				msg := "the hub closed the stream"
				if err != nil {
					msg = err.Error()
				}
				_ = out.Encode(map[string]any{"type": "hub", "data": map[string]any{"connected": false, "error": msg}})
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(wait):
				}
				wait = min(wait*2, 30*time.Second)
			}
		},
	}
	c.Flags().StringVar(&hubURL, "hub", "", "the hub's URL")
	c.Flags().BoolVar(&readings, "machine-stats", false, "also follow each machine's reading as it changes")
	c.Flags().BoolVar(&ports, "ports", false, "also follow the ports that open and close")
	c.Flags().BoolVar(&repos, "git", false, "also follow the repositories that move")
	return c
}

// eventsPath is the events stream with the kinds asked for.
func eventsPath(readings, ports, repos bool) string {
	var q []string
	if repos {
		q = append(q, "git=1")
	}
	if readings {
		q = append(q, "machine_stats=1")
	}
	if ports {
		q = append(q, "ports=1")
	}
	if len(q) == 0 {
		return "/v1/events"
	}
	return "/v1/events?" + strings.Join(q, "&")
}

// errHubRefused is an answer that waiting will not change: the key is not
// trusted, or the path is wrong.
var errHubRefused = errors.New("the hub refused this device")

func followEvents(ctx context.Context, opts *options, hubURL, path string, out *json.Encoder) error {
	resp, err := signedGet(ctx, opts, hubURL, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%w: %s %s", errHubRefused, resp.Status, strings.TrimSpace(string(body)))
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the hub answered %s", resp.Status)
	}
	_ = out.Encode(map[string]any{"type": "hub", "data": map[string]any{"connected": true}})
	scan := bufio.NewScanner(resp.Body)
	scan.Buffer(make([]byte, 64*1024), 4*1024*1024)
	kind := ""
	for scan.Scan() {
		line := scan.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			kind = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			if err := out.Encode(map[string]any{"type": kind, "data": json.RawMessage(strings.TrimPrefix(line, "data: "))}); err != nil {
				return err
			}
		case line == "":
			kind = ""
		}
	}
	return scan.Err()
}

// signedGet sends a GET signed with this device's key to the hub at hubURL
// or, when hubURL is empty, to each hub in hub.yml in turn until one answers.
func signedGet(ctx context.Context, opts *options, hubURL, path string) (*http.Response, error) {
	if hubURL != "" {
		return signedGetAt(ctx, hubURL, path)
	}
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return nil, err
	}
	f, err := readHubs(dir)
	if err != nil {
		return nil, err
	}
	if len(f.Hubs) == 0 {
		return nil, errors.New("no hub in " + hubFileName + ": give --hub, or run `hub deploy` or `hub join` first")
	}
	var errs []error
	for _, h := range f.Hubs {
		resp, err := signedGetAt(ctx, h.Address, path)
		if err == nil {
			return resp, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", h.Name, err))
	}
	return nil, errors.Join(errs...)
}

func signedGetAt(ctx context.Context, hubURL, path string) (*http.Response, error) {
	stateDir, err := device.Dir()
	if err != nil {
		return nil, err
	}
	signer, err := device.Key(stateDir)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(hubURL, "/")+path, nil)
	if err != nil {
		return nil, fmt.Errorf("building the request: %w", err)
	}
	if err := auth.Sign(req, signer, nil, now()); err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("calling the hub: %w", err)
	}
	return resp, nil
}
