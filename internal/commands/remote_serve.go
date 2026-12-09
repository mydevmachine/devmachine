package commands

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/serve"
	"github.com/mydevmachine/devmachine/internal/sessions"
	"github.com/mydevmachine/devmachine/internal/stats"
	"github.com/spf13/cobra"
)

const (
	serveTokenEnv      = "DEVMACHINE_REMOTE_TOKEN"
	defaultServeListen = "127.0.0.1:7433"
)

// listen is swapped in tests for a port nobody else holds.
var listen = net.Listen

func newRemoteCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "remote",
		Short: "Reach your workspaces from a phone or another program while your computer is off",
		Long: "Devmachine Remote is a second computer that holds your configuration and answers " +
			"for you: it reads the machines, the workspaces and their sessions, and starts, types " +
			"into, reads and ends a session. `remote serve` is the program that answers.",
	}
	c.AddCommand(newRemoteServeCmd(opts))
	return c
}

func newRemoteServeCmd(opts *options) *cobra.Command {
	var (
		address   string
		tokenFile string
		logins    []string
		via       reach
	)
	c := &cobra.Command{
		Use:   "serve",
		Short: "Answer the read and session commands over HTTP, for a client that is not at this computer",
		Long: "It listens on a loopback address and answers, as JSON, what `machines list`, " +
			"`workspaces list`, `sessions` and `stats` answer, and starts, types into, reads and ends " +
			"sessions. It runs on a computer that holds this configuration and can log in to the " +
			"machines, so a phone or another program can reach them while yours is off.\n\n" +
			"Every call carries `Authorization: Bearer <token>`. The token comes from --token-file, " +
			"or from " + serveTokenEnv + " when the flag is left out, and has at least 32 characters. " +
			"It never listens on an address another computer reaches: publish the port inside your " +
			"tailnet with `tailscale serve`, and name who may call with --allow-login.\n\n" +
			"It answers nothing that changes a machine's setup: no sync, expose, dns or credentials.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := serve.CheckLoopback(address); err != nil {
				return err
			}
			token, err := serveToken(tokenFile)
			if err != nil {
				return err
			}
			if _, err := loadConfig(opts); err != nil {
				return err
			}
			l, err := listen("tcp", address)
			if err != nil {
				return fmt.Errorf("listening on %s: %w", address, err)
			}
			ctx, stop := stopSignals(cmd.Context())
			defer stop()
			cmd.PrintErrf("Serving on http://%s. Stop with Ctrl-C.\n", l.Addr())
			return serve.Run(ctx, l, serve.Handler(serveBackend{opts, via}, serve.Options{
				Token: token, Logins: logins, Timeout: sessionsTimeout, Log: cmd.ErrOrStderr(), Version: version,
			}))
		},
	}
	c.Flags().StringVar(&address, "listen", defaultServeListen, "the loopback address and port to listen on")
	c.Flags().StringVar(&tokenFile, "token-file", "",
		"a file holding the token, readable only by its owner (default: $"+serveTokenEnv+")")
	c.Flags().StringArrayVar(&logins, "allow-login", nil,
		"answer only this tailnet login, as `tailscale serve` reports it (repeatable)")
	c.Flags().StringVar(&via.identity, "identity", "",
		"a private key to log in to the workspaces with, in place of the one the configuration names")
	c.Flags().BoolVar(&via.gate, "gate", false,
		"the key opens only the remote gate on each workspace (the devmachine-remote-gate package), not a shell")
	return c
}

// serveToken reads the token and refuses one that others on the computer
// could read or that is short enough to guess.
func serveToken(file string) (string, error) {
	if file == "" {
		token := strings.TrimSpace(os.Getenv(serveTokenEnv))
		if token == "" {
			return "", fmt.Errorf("no token: give --token-file, or set %s. `openssl rand -hex 32` makes one", serveTokenEnv)
		}
		return token, serve.CheckToken(token)
	}
	info, err := os.Stat(file)
	if err != nil {
		return "", fmt.Errorf("reading the token file: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("%s can be read by other accounts: run `chmod 600 %s`", file, file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("reading the token file: %w", err)
	}
	token := strings.TrimSpace(string(b))
	return token, serve.CheckToken(token)
}

// serveBackend answers each call from the configuration as it is on disk at
// that moment.
type serveBackend struct {
	opts *options
	via  reach
}

func (b serveBackend) config() (config.Config, string, error) {
	cfg, err := loadConfig(b.opts)
	if err != nil {
		return config.Config{}, "", err
	}
	dir, _, err := config.Dir(b.opts.configDir)
	if err != nil {
		return config.Config{}, "", err
	}
	return cfg, dir, nil
}

func (b serveBackend) Machines(context.Context) (any, error) {
	cfg, dir, err := b.config()
	if err != nil {
		return nil, err
	}
	return asJSON(dir, cfg).Machines, nil
}

func (b serveBackend) Workspaces(context.Context) (any, error) {
	cfg, _, err := b.config()
	if err != nil {
		return nil, err
	}
	return workspaceRows(cfg), nil
}

func (b serveBackend) Sessions(ctx context.Context, names []string) (any, error) {
	cfg, _, err := b.config()
	if err != nil {
		return nil, err
	}
	chosen, unknown := chooseSessionWorkspaces(cfg, names)
	return append(collectSessions(ctx, cfg, b.via, chosen), unknown...), nil
}

func (b serveBackend) Stats(ctx context.Context, machine string) (any, error) {
	cfg, _, err := b.config()
	if err != nil {
		return nil, err
	}
	m, err := knownMachine(cfg, machine)
	if err != nil {
		return nil, err
	}
	// Stats are read by the administrative account, which a gated key never
	// reaches.
	if b.via.gate {
		return nil, fmt.Errorf("%w: stats are not read through the gate", serve.ErrUnavailable)
	}
	client, _, err := dial(ctx, b.via.machine(m), "")
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return stats.Collect(ctx, client)
}

func (b serveBackend) inWorkspace(ctx context.Context, workspace string, do func(context.Context, remote.Client) error) error {
	cfg, _, err := b.config()
	if err != nil {
		return err
	}
	if _, err := cfg.Workspace(workspace); err != nil {
		return fmt.Errorf("%w: %w", serve.ErrUnknown, err)
	}
	return inWorkspace(ctx, cfg, b.via, workspace, do)
}

func (b serveBackend) CreateSession(ctx context.Context, workspace string, r sessions.CreateRequest) error {
	return b.inWorkspace(ctx, workspace, func(ctx context.Context, c remote.Client) error {
		return sessions.Create(ctx, c, r)
	})
}

func (b serveBackend) Send(ctx context.Context, workspace, session, text string, submit bool) error {
	return b.inWorkspace(ctx, workspace, func(ctx context.Context, c remote.Client) error {
		return sessions.Send(ctx, c, session, text, submit)
	})
}

func (b serveBackend) Screen(ctx context.Context, workspace, session string, lines int) (string, error) {
	var screen string
	err := b.inWorkspace(ctx, workspace, func(ctx context.Context, c remote.Client) error {
		var err error
		screen, err = sessions.Screen(ctx, c, session, lines)
		return err
	})
	return screen, err
}

func (b serveBackend) Kill(ctx context.Context, workspace, session string) error {
	return b.inWorkspace(ctx, workspace, func(ctx context.Context, c remote.Client) error {
		return sessions.Kill(ctx, c, session)
	})
}

func (b serveBackend) Keys(ctx context.Context, workspace, session string, keys []string) error {
	return b.inWorkspace(ctx, workspace, func(ctx context.Context, c remote.Client) error {
		return sessions.Keys(ctx, c, session, keys)
	})
}

func (b serveBackend) Exec(ctx context.Context, workspace, command string) (sessions.ExecResult, error) {
	var result sessions.ExecResult
	err := b.inWorkspace(ctx, workspace, func(ctx context.Context, c remote.Client) error {
		var err error
		result, err = sessions.Exec(ctx, c, command)
		return err
	})
	return result, err
}

// knownMachine needs the name spelled out: over HTTP there is no "the only
// machine" to fall back on.
func knownMachine(cfg config.Config, name string) (config.Machine, error) {
	for _, m := range cfg.Machines {
		if m.Name == name {
			return m, nil
		}
	}
	return config.Machine{}, fmt.Errorf("%w: %w", serve.ErrUnknown, errors.New("no machine named "+name))
}
