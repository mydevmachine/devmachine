package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mydevmachine/devmachine/internal/hub"
	"net"
	"os"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/sentinel"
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
		Long: "Devmachine Remote is a second computer that answers for you: it reads the " +
			"workspaces you let it reach and their sessions, and starts, types into, reads and ends " +
			"a session. The " + remotePackage + " package sets it up on a workspace of its own; " +
			"`allow` and `deny` choose what it reaches, `pair` and `revoke` choose who may call it. " +
			"`serve` and `token` are what runs on the Remote itself.",
	}
	var name string
	c.PersistentFlags().StringVar(&name, "remote", "", "which Remote, by its workspace's name (default: the only one)")
	c.AddCommand(newRemoteServeCmd(opts), newRemoteTokenCmd(opts),
		newRemoteStatusCmd(opts, &name), newRemoteAllowCmd(opts, &name), newRemoteDenyCmd(opts, &name),
		newRemotePushCmd(opts, &name), newRemotePairCmd(opts, &name), newRemoteRevokeCmd(opts, &name))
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
			clients, err := serveClients(tokenFile)
			if err != nil {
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
				Clients: clients, Logins: logins, Timeout: sessionsTimeout, Log: cmd.ErrOrStderr(), Version: version,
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

// serveClients says who may call: the clients of the token file, read again
// on every request, or the one token of the environment.
func serveClients(file string) (func() ([]serve.Client, error), error) {
	if file == "" {
		token := strings.TrimSpace(os.Getenv(serveTokenEnv))
		if token == "" {
			return nil, fmt.Errorf("no token: give --token-file, or set %s. `devmachine remote token add <name> --token-file <file>` makes one", serveTokenEnv)
		}
		return serve.OneToken(token), serve.CheckToken(token)
	}
	// Read once now, so a file that is missing or open to others stops the
	// start rather than every call.
	if _, err := serve.ReadTokens(file); err != nil {
		return nil, err
	}
	return serve.FromFile(file), nil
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
		return config.Config{}, "", fmt.Errorf("%w: %w", serve.ErrNoConfiguration, err)
	}
	dir, _, err := config.Dir(b.opts.configDir)
	if err != nil {
		return config.Config{}, "", fmt.Errorf("%w: %w", serve.ErrNoConfiguration, err)
	}
	return cfg, dir, nil
}

func (b serveBackend) Machines(context.Context) (any, error) {
	cfg, dir, err := b.config()
	if err != nil {
		return nil, err
	}
	rows := asJSON(dir, cfg).Machines
	if b.via.sentinels != nil {
		return withSentinels(rows, b.via.sentinels)
	}
	return rows, nil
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
	if b.via.verifying(m, "") {
		var snapshot json.RawMessage
		return snapshot, b.via.call(ctx, m, hub.Request{Op: sentinel.OpStats}, &snapshot)
	}
	if c, ok := b.via.sentinelFor(m, nil); ok {
		return stats.Collect(ctx, c)
	}
	// A machine served by its workspaces' sentinels alone has no sentinel to
	// ask: its figures are those their latest beat carried.
	if b.via.sentinels != nil && b.via.sentinels.Online(m.Name) {
		if s, ok := b.via.sentinels.State(m.Name); ok && len(s.Stats) > 0 && now().Sub(s.LastSeen) <= hub.OfflineAfter {
			return s.Stats, nil
		}
	}
	client, _, err := dial(ctx, b.via.machine(m), "")
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return stats.Collect(ctx, client)
}

func (b serveBackend) machineFor(workspace string) (config.Machine, config.Workspace, error) {
	cfg, _, err := b.config()
	if err != nil {
		return config.Machine{}, config.Workspace{}, err
	}
	return cfg.MachineFor(workspace)
}

func (b serveBackend) inWorkspace(ctx context.Context, workspace string, do func(context.Context, remote.Client) error) error {
	return b.inWorkspaceFor(ctx, sessionsTimeout, workspace, do)
}

func (b serveBackend) inWorkspaceFor(ctx context.Context, limit time.Duration, workspace string, do func(context.Context, remote.Client) error) error {
	cfg, _, err := b.config()
	if err != nil {
		return err
	}
	if _, err := cfg.Workspace(workspace); err != nil {
		return fmt.Errorf("%w: %w", serve.ErrUnknown, err)
	}
	return inWorkspaceFor(ctx, limit, cfg, b.via, workspace, do)
}

// deviceOrigin is what the asking device signed, when a device did, for a
// read a sentinel past its cut-over checks as it checks a change.
func deviceOrigin(ctx context.Context) *hub.Origin {
	if o, ok := hub.OriginFrom(ctx); ok {
		return &o
	}
	return nil
}

// change sends a change to a sentinel that checks the asking device: the
// typed operation the device's own request means, with that request beside
// it. It reports false when the machine is reached the earlier way.
func (b serveBackend) change(ctx context.Context, limit time.Duration, workspace string, input *sessions.File, out any) (bool, error) {
	origin, ok := hub.OriginFrom(ctx)
	if !ok {
		return false, nil
	}
	cfg, _, err := b.config()
	if err != nil {
		return true, err
	}
	m, w, err := cfg.MachineFor(workspace)
	if err != nil {
		return true, fmt.Errorf("%w: %w", serve.ErrUnknown, err)
	}
	if !b.via.verifying(m, workspace) {
		return false, nil
	}
	want, err := sentinel.Expected(origin)
	if err != nil || want.Workspace != workspace {
		return true, fmt.Errorf("%w: the request does not name a change for %s", serve.ErrForbidden, workspace)
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if input != nil {
		id, withdraw, err := b.via.sentinels.OfferFor(m.Name, workspace, input.Body)
		if err != nil {
			return true, err
		}
		defer withdraw()
		want.Args["input"], want.Args["size"] = id, input.Size
	}
	return true, b.via.call(ctx, m, hub.Request{
		Op: want.Op, Workspace: workspace, User: w.LinuxUser(), Args: want.Args, Origin: &origin,
	}, out)
}

func (b serveBackend) CreateSession(ctx context.Context, workspace string, r sessions.CreateRequest) error {
	if done, err := b.change(ctx, sessionsTimeout, workspace, nil, nil); done {
		return err
	}
	return b.inWorkspace(ctx, workspace, func(ctx context.Context, c remote.Client) error {
		return sessions.Create(ctx, c, r)
	})
}

func (b serveBackend) Send(ctx context.Context, workspace, session, text string, submit bool) error {
	if done, err := b.change(ctx, sessionsTimeout, workspace, nil, nil); done {
		return err
	}
	return b.inWorkspace(ctx, workspace, func(ctx context.Context, c remote.Client) error {
		return sessions.Send(ctx, c, session, text, submit)
	})
}

func (b serveBackend) Screen(ctx context.Context, workspace, session string, lines int) (string, error) {
	if m, w, err := b.machineFor(workspace); err == nil && b.via.verifying(m, workspace) {
		var out struct {
			Screen string `json:"screen"`
		}
		ctx, cancel := context.WithTimeout(ctx, sessionsTimeout)
		defer cancel()
		err := b.via.call(ctx, m, hub.Request{Op: sentinel.OpSessionsScreen, Workspace: workspace, User: w.LinuxUser(),
			Args: map[string]any{"name": session, "lines": lines}, Origin: deviceOrigin(ctx)}, &out)
		return out.Screen, err
	}
	var screen string
	err := b.inWorkspace(ctx, workspace, func(ctx context.Context, c remote.Client) error {
		var err error
		screen, err = sessions.Screen(ctx, c, session, lines)
		return err
	})
	return screen, err
}

func (b serveBackend) Kill(ctx context.Context, workspace, session string) error {
	if done, err := b.change(ctx, sessionsTimeout, workspace, nil, nil); done {
		return err
	}
	return b.inWorkspace(ctx, workspace, func(ctx context.Context, c remote.Client) error {
		return sessions.Kill(ctx, c, session)
	})
}

func (b serveBackend) Keys(ctx context.Context, workspace, session string, keys []string) error {
	if done, err := b.change(ctx, sessionsTimeout, workspace, nil, nil); done {
		return err
	}
	return b.inWorkspace(ctx, workspace, func(ctx context.Context, c remote.Client) error {
		return sessions.Keys(ctx, c, session, keys)
	})
}

func (b serveBackend) Exec(ctx context.Context, workspace, command string) (sessions.ExecResult, error) {
	var result sessions.ExecResult
	if done, err := b.change(ctx, serve.MaxRunSeconds*time.Second, workspace, nil, &result); done {
		return result, err
	}
	err := b.inWorkspace(ctx, workspace, func(ctx context.Context, c remote.Client) error {
		var err error
		result, err = sessions.Exec(ctx, c, command)
		return err
	})
	return result, err
}

func (b serveBackend) SaveFile(ctx context.Context, workspace string, f sessions.File) (string, error) {
	var saved struct {
		Path string `json:"path"`
	}
	if done, err := b.change(ctx, serve.FileTimeout, workspace, &f, &saved); done {
		return saved.Path, err
	}
	var path string
	err := b.inWorkspaceFor(ctx, serve.FileTimeout, workspace, func(ctx context.Context, c remote.Client) error {
		var err error
		path, err = sessions.SaveFile(ctx, c, f)
		return err
	})
	if errors.Is(err, sentinel.ErrOldSentinel) {
		return "", fmt.Errorf("%w: %w", serve.ErrUnavailable, err)
	}
	return path, err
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

func newRemoteTokenCmd(opts *options) *cobra.Command {
	var file string
	c := &cobra.Command{
		Use:   "token",
		Short: "The clients that may call `remote serve`, one token each",
		Long: "Each client that calls `remote serve` has a token of its own, so one can be taken " +
			"away without the others noticing. The file keeps only a hash of each token: a token is " +
			"shown once, when `add` makes it. These commands work on the file on this computer, " +
			"which is the one `remote serve` runs on, and take effect on the next call.",
	}
	c.PersistentFlags().StringVar(&file, "token-file", "", "the token file `remote serve` reads")
	_ = c.MarkPersistentFlagRequired("token-file")

	add := &cobra.Command{
		Use:   "add <name>",
		Short: "Make a token for a new client and show it, once",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			token, err := serve.AddToken(file, args[0])
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]string{"name": args[0], "token": token})
			}
			cmd.Println(token)
			cmd.PrintErrf("This is the only time the token for %s is shown.\n", args[0])
			return nil
		},
	}
	rm := &cobra.Command{
		Use:   "rm <name>",
		Short: "Take a client's token away",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			found, err := serve.RemoveToken(file, args[0])
			if err != nil {
				return err
			}
			if !found {
				return fmt.Errorf("no client named %q has a token", args[0])
			}
			if opts.format != formatJSON {
				cmd.Printf("%s can no longer call.\n", args[0])
			}
			return nil
		},
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "The clients that have a token",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			clients, err := serve.ReadTokens(file)
			if err != nil {
				return err
			}
			names := make([]string, 0, len(clients))
			for _, c := range clients {
				names = append(names, c.Name)
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), map[string][]string{"clients": names})
			}
			for _, name := range names {
				cmd.Println(name)
			}
			return nil
		},
	}
	c.AddCommand(add, rm, list)
	return c
}

// streamSilence is how long a sentinel's stream may stay silent, pings
// included, before the hub takes it for gone.
const streamSilence = 45 * time.Second

// streamLimit bounds one stream over SSH, which holds a connection.
const streamLimit = 24 * time.Hour

// Follow follows a session: through the workspace's sentinel when it can
// stream, over SSH when no sentinel serves the machine. A sentinel that
// cannot stream, or a gated key, leaves the caller to read the screen.
func (b serveBackend) Follow(ctx context.Context, workspace, session string, send func(sessions.Frame) error) error {
	m, w, err := b.machineFor(workspace)
	if err != nil {
		return fmt.Errorf("%w: %w", serve.ErrUnknown, err)
	}
	if b.via.sentinels == nil || b.via.gate || !b.via.sentinels.Serves(m.Name, workspace) {
		return b.inWorkspaceFor(ctx, streamLimit, workspace, func(ctx context.Context, c remote.Client) error {
			return sessions.Follow(ctx, c, session, send)
		})
	}
	if _, has := b.via.sentinels.CapableFor(m.Name, workspace, sentinel.CapSessionsStream); !has {
		return sessions.ErrNoStream
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	id, batches, done, err := b.via.sentinels.ExpectOutput(m.Name, workspace)
	if err != nil {
		return err
	}
	defer done()
	called := make(chan error, 1)
	go func() {
		called <- b.via.call(ctx, m, hub.Request{Op: sentinel.OpSessionsStream, Workspace: workspace, User: w.LinuxUser(),
			Args: map[string]any{"name": session, "output": id}, Origin: deviceOrigin(ctx)}, nil)
	}()
	silent := time.NewTimer(streamSilence)
	defer silent.Stop()
	for {
		select {
		case err := <-called:
			// The answer comes once the sentinel stopped posting; what it
			// posted before is still queued.
			for {
				select {
				case batch := <-batches:
					if ferr := sendBatch(batch, send); ferr != nil {
						return ferr
					}
					continue
				default:
				}
				break
			}
			return err
		case batch := <-batches:
			if err := sendBatch(batch, send); err != nil {
				return err
			}
			silent.Reset(streamSilence)
		case <-silent.C:
			return fmt.Errorf("the sentinel on %s stopped sending the stream", m.Name)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func sendBatch(batch []json.RawMessage, send func(sessions.Frame) error) error {
	for _, raw := range batch {
		var f sessions.Frame
		if err := json.Unmarshal(raw, &f); err != nil {
			return fmt.Errorf("reading the sentinel's stream: %w", err)
		}
		if f.Kind != sessions.FrameScreen && f.Kind != sessions.FrameOutput {
			continue
		}
		if err := send(f); err != nil {
			return err
		}
	}
	return nil
}
