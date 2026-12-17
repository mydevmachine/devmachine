package commands

import (
	"bytes"
	"context"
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
			"trusted in " + auth.FileName + ". --hub defaults to the address in " + hubFileName + ".",
		Example: "  devmachine hub get /v1/machines\n  devmachine hub get /v1/sessions?workspace=alice",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if hubURL == "" {
				dir, _, err := config.Dir(opts.configDir)
				if err != nil {
					return err
				}
				h, ok, err := readHubHolder(dir)
				if err != nil {
					return err
				}
				if !ok || h.Address == "" {
					return errors.New("no hub address: give --hub, or take over with `hub takeover --address`")
				}
				hubURL = h.Address
			}
			stateDir, err := device.Dir()
			if err != nil {
				return err
			}
			signer, err := device.Key(stateDir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(hubURL, "/")+args[0], bytes.NewReader(nil))
			if err != nil {
				return fmt.Errorf("building the request: %w", err)
			}
			if err := auth.Sign(req, signer, nil, now()); err != nil {
				return err
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return fmt.Errorf("calling the hub: %w", err)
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
