package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/mydevmachine/devmachine/internal/serve"
	"io"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/sentinel"
	"github.com/mydevmachine/devmachine/internal/sessions"
	"github.com/spf13/cobra"
)

// reach is how a command logs in to a workspace. The zero value is how the
// person at this computer does: their own key, and a shell on the other side.
type reach struct {
	// identity is a private key to log in with in place of the one the
	// configuration names for the machine.
	identity string
	// gate says the key opens only the remote gate, so each call is one of
	// the gate's commands.
	gate bool
	// sentinels, on a hub, reach a machine through its sentinel when one is
	// connected, and over SSH otherwise.
	sentinels *hub.Registry
}

// sentinelFor is the machine's sentinel as a client, when the hub has one
// connected for it. A gated key reaches only the gate, never a sentinel.
func (r reach) sentinelFor(m config.Machine, w *config.Workspace) (remote.Client, bool) {
	c := sentinel.Client{Hub: r.sentinels, Machine: m.Name}
	if w != nil {
		c.Workspace, c.User = w.Name, w.LinuxUser()
	}
	if r.sentinels == nil || r.gate || !r.sentinels.Serves(m.Name, c.Workspace) {
		return nil, false
	}
	return c, true
}

// verifying says the machine's sentinel checks the asking device, so it
// gets typed operations, never the hub's own commands.
func (r reach) verifying(m config.Machine, workspace string) bool {
	if r.sentinels == nil || r.gate || !r.sentinels.Serves(m.Name, workspace) {
		return false
	}
	return r.sentinels.Verifies(m.Name, workspace)
}

// call sends one typed operation to the machine's sentinel and reads its
// answer into out.
func (r reach) call(ctx context.Context, m config.Machine, req hub.Request, out any) error {
	resp, err := r.sentinels.Call(ctx, m.Name, req)
	if err != nil {
		return err
	}
	if resp.Kind == sentinel.KindForbidden {
		return fmt.Errorf("%w: %s", serve.ErrForbidden, resp.Error)
	}
	if !resp.OK {
		return sentinel.ErrorOf(resp)
	}
	if out == nil || len(resp.Result) == 0 {
		return nil
	}
	if err := json.Unmarshal(resp.Result, out); err != nil {
		return fmt.Errorf("reading the sentinel's answer: %w", err)
	}
	return nil
}

func (r reach) machine(m config.Machine) config.Machine {
	if r.identity != "" {
		m.Key, m.KeyFile, m.AgentKey, m.AgentKeyFile = r.identity, r.identity, "", ""
	}
	return m
}

func (r reach) client(c remote.Client) remote.Client {
	if r.gate {
		return sessions.Gated(c)
	}
	return c
}

// inWorkspace logs in to a workspace's account and hands the connection to do.
func inWorkspace(ctx context.Context, cfg config.Config, via reach, workspace string, do func(context.Context, remote.Client) error) error {
	return inWorkspaceFor(ctx, sessionsTimeout, cfg, via, workspace, do)
}

// inWorkspaceFor is inWorkspace with a time limit of its own.
// inWorkspaceFor is inWorkspace with a time limit of its own.
func inWorkspaceFor(ctx context.Context, limit time.Duration, cfg config.Config, via reach, workspace string, do func(context.Context, remote.Client) error) error {
	m, w, err := cfg.MachineFor(workspace)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if c, ok := via.sentinelFor(m, &w); ok {
		return do(ctx, c)
	}
	client, _, err := dialMux(ctx, via.machine(m), w.LinuxUser())
	if err != nil {
		return err
	}
	defer client.Close()
	if c, ok := client.(loginer); ok {
		if err := c.Login(ctx); err != nil {
			return err
		}
	}
	return do(ctx, via.client(client))
}

func newSessionsNewCmd(opts *options) *cobra.Command {
	var r sessions.CreateRequest
	c := &cobra.Command{
		Use:   "new <workspace> <name>",
		Short: "Start a session in a workspace, without opening it",
		Long: "It starts a detached tmux session in the workspace. --dir is the folder it starts in, " +
			"the account's home when left out. --command is typed into the session and sent, " +
			"for example `claude`; without it the session holds a shell.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			r.Name = args[1]
			err = inWorkspace(cmd.Context(), cfg, reach{}, args[0], func(ctx context.Context, client remote.Client) error {
				return sessions.Create(ctx, client, r)
			})
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), sessionRef{Workspace: args[0], Name: r.Name})
			}
			cmd.Printf("Started %s in %s.\n", r.Name, args[0])
			return nil
		},
	}
	c.Flags().StringVar(&r.Directory, "dir", "", "the folder the session starts in (default: the account's home)")
	c.Flags().StringVar(&r.Command, "command", "", "a command to type into the session and send")
	return c
}

type sessionRef struct {
	Workspace string `json:"workspace"`
	Name      string `json:"name"`
}

func newSessionsSendCmd(opts *options) *cobra.Command {
	var noEnter bool
	c := &cobra.Command{
		Use:   "send <workspace> <name> <text>",
		Short: "Type text into a session and press Return",
		Long: "It types the text into the session as if at its keyboard, then presses Return. " +
			"A text of `-` is read from standard input. --no-enter leaves the text unsent.",
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			text := args[2]
			if text == "-" {
				b, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return fmt.Errorf("reading the text: %w", err)
				}
				text = strings.TrimRight(string(b), "\n")
			}
			return inWorkspace(cmd.Context(), cfg, reach{}, args[0], func(ctx context.Context, client remote.Client) error {
				return sessions.Send(ctx, client, args[1], text, !noEnter)
			})
		},
	}
	c.Flags().BoolVar(&noEnter, "no-enter", false, "type the text and do not press Return")
	return c
}

func newSessionsScreenCmd(opts *options) *cobra.Command {
	var lines int
	c := &cobra.Command{
		Use:   "screen <workspace> <name>",
		Short: "Print what a session shows",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			var screen string
			err = inWorkspace(cmd.Context(), cfg, reach{}, args[0], func(ctx context.Context, client remote.Client) error {
				var err error
				screen, err = sessions.Screen(ctx, client, args[1], lines)
				return err
			})
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), struct {
					sessionRef
					Screen string `json:"screen"`
				}{sessionRef{Workspace: args[0], Name: args[1]}, screen})
			}
			cmd.Println(screen)
			return nil
		},
	}
	c.Flags().IntVar(&lines, "lines", sessions.DefaultScreenLines,
		fmt.Sprintf("how many lines back to read, %d at most", sessions.MaxScreenLines))
	return c
}

func newSessionsKeysCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "keys <workspace> <name> <key>...",
		Short: "Press keys in a session by name, such as Escape or C-c",
		Long: "It presses the keys text cannot say. The keys are Enter, Escape, Tab, BTab, BSpace, " +
			"Space, Up, Down, Left, Right, Home, End, PageUp, PageDown, and C- with a letter, " +
			"such as C-c. Up to 32 in one call.",
		Args: cobra.MinimumNArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			return inWorkspace(cmd.Context(), cfg, reach{}, args[0], func(ctx context.Context, client remote.Client) error {
				return sessions.Keys(ctx, client, args[1], args[2:])
			})
		},
	}
}

func newSessionsKillCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "kill <workspace> <name>",
		Short: "End a session and every program in it",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			err = inWorkspace(cmd.Context(), cfg, reach{}, args[0], func(ctx context.Context, client remote.Client) error {
				return sessions.Kill(ctx, client, args[1])
			})
			if err != nil {
				return err
			}
			if opts.format != formatJSON {
				cmd.Printf("Ended %s in %s.\n", args[1], args[0])
			}
			return nil
		},
	}
}
