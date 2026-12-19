package commands

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

func newHubFollowCmd(opts *options) *cobra.Command {
	var (
		hubURL string
		asJSON bool
		raw    bool
	)
	c := &cobra.Command{
		Use:   "follow <workspace> <session>",
		Short: "Follow a session live through a hub",
		Long: "It opens one stream from the hub and writes what the session shows: its screen first, then " +
			"what it prints, as a terminal would get it, until the session ends or you stop it. It does " +
			"not type anything into the session. Sequences that reach past the screen, such as a clipboard " +
			"write or a window title, are left out unless --raw. --json writes each event instead, one JSON line: " +
			"{\"type\": \"screen\"|\"output\"|\"end\", \"data\"}, the bytes base64 in data.data.\n\n" +
			"A hub or machine that cannot stream answers no-stream; read the screen with " +
			"`devmachine sessions screen` instead.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := stopSignals(cmd.Context())
			defer stop()
			path := "/v1/workspaces/" + url.PathEscape(args[0]) + "/sessions/" + url.PathEscape(args[1]) + "/stream"
			resp, err := signedGet(ctx, opts, hubURL, path)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				return fmt.Errorf("the hub answered %s: %s", resp.Status, strings.TrimSpace(string(body)))
			}
			out := cmd.OutOrStdout()
			if !raw && !asJSON {
				out = &screenOnly{w: out}
			}
			err = readFollow(resp.Body, out, asJSON)
			if ctx.Err() != nil {
				return nil
			}
			return err
		},
	}
	c.Flags().StringVar(&hubURL, "hub", "", "the hub's URL")
	c.Flags().BoolVar(&asJSON, "json", false, "write each event as a JSON line instead of the bytes")
	c.Flags().BoolVar(&raw, "raw", false, "pass every byte, clipboard and title sequences included")
	return c
}

// readFollow writes a session stream's events to out, as bytes or as JSON
// lines. An end that carries an error is returned.
func readFollow(r io.Reader, out io.Writer, asJSON bool) error {
	enc := json.NewEncoder(out)
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 64*1024), 8*1024*1024)
	kind := ""
	for scan.Scan() {
		line := scan.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			kind = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			raw := json.RawMessage(strings.TrimPrefix(line, "data: "))
			if asJSON {
				if err := enc.Encode(map[string]any{"type": kind, "data": raw}); err != nil {
					return err
				}
			}
			var data struct {
				Data  []byte `json:"data"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(raw, &data); err != nil {
				return fmt.Errorf("reading the stream: %w", err)
			}
			if kind == "end" {
				if data.Error != "" {
					return fmt.Errorf("the stream ended: %s", data.Error)
				}
				return nil
			}
			if !asJSON {
				if _, err := out.Write(data.Data); err != nil {
					return err
				}
			}
		case line == "":
			kind = ""
		}
	}
	return scan.Err()
}

// screenOnly passes what draws on the screen and drops the string sequences
// (OSC, DCS, APC, PM, SOS) a program can use to reach past it: the
// clipboard, the window title, the terminal's own settings. A session's
// output is not the operator's to trust. Only the ESC forms are read: the
// one-byte C1 forms are also bytes inside UTF-8 characters.
type screenOnly struct {
	w     io.Writer
	state int
}

const (
	plain = iota
	escape
	inString
	stringEscape
)

func (s *screenOnly) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p))
	for _, b := range p {
		switch s.state {
		case plain:
			if b == 0x1b {
				s.state = escape
				continue
			}
			out = append(out, b)
		case escape:
			switch b {
			case ']', 'P', '_', '^', 'X':
				s.state = inString
			default:
				s.state = plain
				out = append(out, 0x1b, b)
			}
		case inString:
			switch b {
			case 0x07:
				s.state = plain
			case 0x1b:
				s.state = stringEscape
			}
		case stringEscape:
			if b == '\\' {
				s.state = plain
			} else {
				s.state = inString
			}
		}
	}
	if _, err := s.w.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}
