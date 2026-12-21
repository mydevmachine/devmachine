package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/delegate"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/layer"
	"github.com/mydevmachine/devmachine/internal/pair"
	"github.com/mydevmachine/devmachine/internal/serve"
	"github.com/mydevmachine/devmachine/internal/trust"
	"github.com/spf13/cobra"
)

// sweepEvery is how often the hub looks for sentinels that went silent.
const sweepEvery = 10 * time.Second

func newHubCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "hub",
		Short: "The computer that answers for the whole network: its API, its sentinels and its events",
		Long: "The hub is `remote serve` grown up. It answers the same API, and also: devices trusted in " +
			auth.FileName + " sign their requests with their own key instead of a token; sentinels on the " +
			"machines dial it and answer for their machine, so a machine with a sentinel is reached " +
			"without logging in to it; and /v1/events streams what changes.",
	}
	c.AddCommand(newHubServeCmd(opts))
	c.AddCommand(newHubDeployCmd(opts), newHubUndeployCmd(opts), newHubJoinCmd(opts), newHubLeaveCmd(opts), newHubStatusCmd(opts), newHubSyncCmd(opts), newHubGetCmd(opts), newHubEventsCmd(opts), newHubFollowCmd(opts))
	return c
}

func newHubServeCmd(opts *options) *cobra.Command {
	var (
		address   string
		tokenFile string
		logins    []string
		gitSync   time.Duration
		anchor    string
		head      string
		pairing   bool
	)
	c := &cobra.Command{
		Use:   "serve",
		Short: "Serve the hub on a loopback address",
		Long: "Like `remote serve`, it listens on loopback only: publish it in your tailnet with " +
			"`tailscale serve`. Tokens from --token-file still work, for clients that have no key of " +
			"their own. A machine whose sentinel is connected is reached through it; any other machine " +
			"is reached over SSH, as before.\n\n" +
			"--git-sync keeps the configuration's repository in step with its remote: it pulls when it " +
			"can fast-forward and pushes the commits the CLI made, every interval.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := serve.CheckLoopback(address); err != nil {
				return err
			}
			clients, err := hubClients(tokenFile)
			if err != nil {
				return err
			}
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			l, err := listen("tcp", address)
			if err != nil {
				return fmt.Errorf("listening on %s: %w", address, err)
			}
			ctx, stop := stopSignals(cmd.Context())
			defer stop()
			stateDir, err := device.Dir()
			if err != nil {
				return err
			}
			signer, err := device.Key(stateDir)
			if err != nil {
				return err
			}
			broker := hub.NewBroker()
			reg := hub.NewRegistry(broker)
			reg.SetSigner(signer)
			go sweep(ctx, reg)
			reader := &sessionsReader{opts: opts, reg: reg}
			go watchSessions(ctx, reader, hub.FeedEvery)
			devices := func() (auth.File, error) { return auth.Read(dir) }
			var trustOpts *serve.TrustOptions
			if anchor != "" {
				store, err := trust.Open(stateDir, anchor)
				if err != nil {
					return err
				}
				if head != "" {
					h, err := trust.ParseHead(head)
					if err != nil {
						return err
					}
					store.Pin(h)
				}
				log := cmd.ErrOrStderr()
				store.OnRecovery(func(u trust.RecoveryUse) {
					// Its use is announced, so it cannot go unnoticed.
					fmt.Fprintf(log, "The recovery key signed entry %d: %s %s.\n", u.Seq, u.Op, u.Device)
					broker.Publish(hub.Event{Type: hub.EventRecovery, Data: u})
				})
				devices = store.AuthFile
				trustOpts = &serve.TrustOptions{Store: store, Readers: hubReaders(dir, signer.PublicKey())}
				go exchangeTrust(ctx, store, dir, signer, trustExchangeEvery, cmd.ErrOrStderr())
				cmd.PrintErrf("Trusting the registry anchored at %s, not %s.\n", anchor, auth.FileName)
			}
			private := layer.Open(stateDir)
			arrived := make(chan struct{}, 1)
			var using sync.Mutex
			usePrivate := func() {
				using.Lock()
				defer using.Unlock()
				activatePrivate(dir, private, cmd.ErrOrStderr())
			}
			go exchangePrivate(ctx, private, dir, signer, func() (auth.File, error) { return devices() }, privateExchangeEvery, cmd.ErrOrStderr(), usePrivate)
			if gitSync > 0 {
				go keepRepoInStep(ctx, dir, gitSync, cmd.ErrOrStderr(), arrived, usePrivate)
			}
			var pairOpts *serve.PairOptions
			if pairing {
				store, err := pair.Open(stateDir)
				if err != nil {
					return err
				}
				pairOpts = &serve.PairOptions{Store: store, Signer: signer}
				cmd.PrintErrln("Pairing new devices with a ticket: on.")
			}
			cmd.PrintErrf("Hub serving on http://%s. Stop with Ctrl-C.\n", l.Addr())
			return serve.Run(ctx, l, serve.Handler(serveBackend{opts: opts, via: reach{sentinels: reg}}, serve.Options{
				Clients: clients, Logins: logins, Timeout: sessionsTimeout, Log: cmd.ErrOrStderr(), Version: version,
				Devices:   devices,
				Hub:       reg,
				Trust:     trustOpts,
				Pair:      pairOpts,
				Delegates: delegatesIn(private, devices),
				Private: &serve.PrivateOptions{Store: private, Readers: hubReaders(dir, signer.PublicKey()), Changed: func() {
					usePrivate()
					// config.yml may have changed with it: fetch it now.
					select {
					case arrived <- struct{}{}:
					default:
					}
				}},
				RefreshSessions: reader.refresh,
			}))
		},
	}
	c.Flags().StringVar(&address, "listen", defaultServeListen, "the loopback address and port to listen on")
	c.Flags().StringVar(&tokenFile, "token-file", "",
		"a file of client tokens, as `remote token` makes it; without it, only signed requests are answered")
	c.Flags().StringArrayVar(&logins, "allow-login", nil,
		"answer only this tailnet login, as `tailscale serve` reports it (repeatable)")
	c.Flags().DurationVar(&gitSync, "git-sync", 0, "pull and push the configuration's repository this often (0: never)")
	c.Flags().StringVar(&anchor, "trust-anchor", "", "")
	_ = c.Flags().MarkHidden("trust-anchor")
	c.Flags().StringVar(&head, "trust-head", "", "")
	_ = c.Flags().MarkHidden("trust-head")
	c.Flags().BoolVar(&pairing, "pairing", false, "")
	_ = c.Flags().MarkHidden("pairing")
	return c
}

// hubClients is serveClients without the demand for a token: a hub whose
// callers all sign their requests needs none.
func hubClients(file string) (func() ([]serve.Client, error), error) {
	if file == "" {
		return func() ([]serve.Client, error) { return nil, nil }, nil
	}
	return serveClients(file)
}

func sweep(ctx context.Context, reg *hub.Registry) {
	tick := time.NewTicker(sweepEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			reg.Sweep()
		}
	}
}

// withSentinels adds, to each machine row, whether a sentinel answers for it.
func withSentinels(rows any, reg *hub.Registry) (any, error) {
	body, err := json.Marshal(rows)
	if err != nil {
		return nil, fmt.Errorf("encoding the machines: %w", err)
	}
	var list []map[string]any
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("decoding the machines: %w", err)
	}
	for _, m := range list {
		name, _ := m["name"].(string)
		state, known := reg.State(name)
		m["sentinel"] = known
		m["online"] = reg.Online(name)
		if known {
			m["last_seen"] = state.LastSeen
			m["sentinel_version"] = state.Version
			if state.Listed {
				m["sentinel_capabilities"] = state.Capabilities
			}
			if names := reg.Sentinels(name); len(names) > 0 {
				m["sentinels"] = names
			}
		}
	}
	return list, nil
}

// delegatesIn reads the delegates from the layer a hub holds. A layer whose
// signer is not trusted any more gives nobody access.
func delegatesIn(store *layer.Store, devices func() (auth.File, error)) func() (delegate.File, error) {
	return func() (delegate.File, error) {
		held, err := store.Held()
		if err != nil || held == nil {
			return delegate.File{}, err
		}
		trusted, err := devices()
		if err != nil {
			return delegate.File{}, err
		}
		if err := held.Verify(trusted); err != nil {
			return delegate.File{}, err
		}
		return delegate.Parse(held.Files)
	}
}
