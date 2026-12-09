package commands

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/sessions"
	"github.com/spf13/cobra"
)

// inWorkspace logs in to a workspace's account and hands the connection to do.
func inWorkspace(ctx context.Context, cfg config.Config, workspace string, do func(context.Context, remote.Client) error) error {
	m, w, err := cfg.MachineFor(workspace)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, sessionsTimeout)
	defer cancel()
	client, _, err := dialMux(ctx, m, w.LinuxUser())
	if err != nil {
		return err
	}
	defer client.Close()
	if c, ok := client.(loginer); ok {
		if err := c.Login(ctx); err != nil {
			return err
		}
	}
	return do(ctx, client)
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
			err = inWorkspace(cmd.Context(), cfg, args[0], func(ctx context.Context, client remote.Client) error {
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
			return inWorkspace(cmd.Context(), cfg, args[0], func(ctx context.Context, client remote.Client) error {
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
			err = inWorkspace(cmd.Context(), cfg, args[0], func(ctx context.Context, client remote.Client) error {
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
			err = inWorkspace(cmd.Context(), cfg, args[0], func(ctx context.Context, client remote.Client) error {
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
