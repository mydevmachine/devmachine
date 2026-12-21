package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// hubFileName lists, in the configuration's repository, the devices that
// run a hub. Every hub answers for the whole network: each sentinel keeps a
// connection to each of them, and a client asks the first that answers.
const hubFileName = "hub.yml"

// hubFormat is the newest version of hub.yml this CLI reads. Format 1 holds
// each hub's address; format 2 leaves the addresses to the private layer of a
// split configuration, so a CLI from before stops and asks to be updated.
const (
	hubFormat        = 2
	hubFormatAddress = 1
)

// errHubAddresses means hub.yml leaves the addresses to a private layer this
// computer does not have. readHubs still answers the names and keys.
var errHubAddresses = errors.New("the hubs' addresses are in the private layer, which is not on this computer: " +
	"`devmachine config sync --hub <address>` takes it from a hub")

// beforeHubPush runs between a hub.yml commit and its push. Tests use it to
// let another device push first.
var beforeHubPush = func() {}

// hubEntry is one hub: the device that runs it, the address sentinels and
// clients reach it at, and its public key, which sentinels pin.
type hubEntry struct {
	Name    string    `yaml:"name" json:"name"`
	Address string    `yaml:"address,omitempty" json:"address"`
	Key     string    `yaml:"key" json:"key"`
	Since   time.Time `yaml:"since" json:"since"`
}

type hubFile struct {
	Format int        `yaml:"format" json:"format"`
	Hubs   []hubEntry `yaml:"hubs" json:"hubs"`
}

func readHubs(dir string) (hubFile, error) {
	f := hubFile{Format: hubFormatAddress, Hubs: []hubEntry{}}
	body, err := os.ReadFile(filepath.Join(dir, hubFileName))
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("reading %s: %w", hubFileName, err)
	}
	if err := yaml.Unmarshal(body, &f); err != nil {
		return f, fmt.Errorf("parsing %s: %w", hubFileName, err)
	}
	if f.Format > hubFormat {
		return f, fmt.Errorf("%s is format %d, newer than this CLI reads: update the CLI", hubFileName, f.Format)
	}
	if f.Hubs == nil {
		f.Hubs = []hubEntry{}
	}
	if f.Format < hubFormat {
		return f, nil
	}
	addresses, err := privateHubAddresses(dir)
	if err != nil {
		return f, err
	}
	for i := range f.Hubs {
		f.Hubs[i].Address = addresses[f.Hubs[i].Name]
		if f.Hubs[i].Address == "" {
			return f, fmt.Errorf("%w (%s has none there)", errHubAddresses, f.Hubs[i].Name)
		}
	}
	return f, nil
}

func privateHubAddresses(dir string) (map[string]string, error) {
	if !config.IsSplit(dir) {
		return nil, errHubAddresses
	}
	return config.PrivateHubs(dir)
}

// knownHubs is the hubs readHubs could find an address for, for a hub that
// runs before the private layer reaches it: it still knows its peers' keys.
func knownHubs(dir string) []hubEntry {
	f, err := readHubs(dir)
	if err != nil && !errors.Is(err, errHubAddresses) {
		return nil
	}
	return f.Hubs
}

// put adds the hub, or replaces the entry with its name.
func (f *hubFile) put(h hubEntry) {
	for i := range f.Hubs {
		if f.Hubs[i].Name == h.Name {
			f.Hubs[i] = h
			return
		}
	}
	f.Hubs = append(f.Hubs, h)
}

func (f *hubFile) remove(name string) bool {
	n := len(f.Hubs)
	f.Hubs = slices.DeleteFunc(f.Hubs, func(h hubEntry) bool { return h.Name == name })
	return len(f.Hubs) != n
}

// writeHubs writes hub.yml in the format f has. Format 2 puts the addresses in
// the private layer and leaves them out of the file.
func writeHubs(dir string, f hubFile) error {
	if f.Format == 0 {
		f.Format = hubFormatAddress
	}
	if f.Format >= hubFormat {
		addresses := map[string]string{}
		hubs := make([]hubEntry, len(f.Hubs))
		for i, h := range f.Hubs {
			addresses[h.Name] = h.Address
			h.Address = ""
			hubs[i] = h
		}
		if err := config.SetPrivateHubs(dir, addresses); err != nil {
			return err
		}
		f.Hubs = hubs
	}
	body, err := yaml.Marshal(f)
	if err != nil {
		return fmt.Errorf("encoding %s: %w", hubFileName, err)
	}
	if err := os.WriteFile(filepath.Join(dir, hubFileName), body, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", hubFileName, err)
	}
	return nil
}

// updateHubs changes hub.yml and shares the change: it brings the
// configuration up to date with its remote, applies change, commits and
// pushes. When another device pushed first, it takes its commit back, pulls
// and applies change again, so two devices editing the list at once both
// land. Without a remote it only commits.
func updateHubs(ctx context.Context, dir, message string, change func(*hubFile) error) error {
	if !repo.IsRepo(dir) {
		return errors.New("the configuration is not a git repository: `devmachine setup git` makes it one; hubs read the configuration from its remote")
	}
	remote, err := repo.HasRemote(ctx, dir)
	if err != nil {
		return err
	}
	for range 3 {
		clean, err := repo.Clean(ctx, dir)
		if err != nil {
			return err
		}
		if !clean {
			return repo.ErrDirty
		}
		if remote != "" {
			if _, err := repo.InStep(ctx, dir); err != nil {
				return err
			}
		}
		f, err := readHubs(dir)
		if err != nil {
			return err
		}
		if err := change(&f); err != nil {
			return err
		}
		before, _ := os.ReadFile(filepath.Join(dir, hubFileName))
		if err := writeHubs(dir, f); err != nil {
			return err
		}
		if f.Format >= hubFormat && len(f.Hubs) > 0 {
			// The hubs learn the addresses before git tells them about a hub.
			if _, err := syncPrivate(ctx, dir, f.Hubs, false); err != nil {
				_ = os.WriteFile(filepath.Join(dir, hubFileName), before, 0o644)
				return fmt.Errorf("the hubs did not take the new address, so nothing was changed: %w", err)
			}
		}
		if err := repo.CommitFiles(ctx, dir, message, hubFileName); errors.Is(err, repo.ErrNothingToCommit) {
			return nil
		} else if err != nil {
			return err
		}
		if remote == "" {
			return nil
		}
		beforeHubPush()
		err = repo.PushHead(ctx, dir)
		if !errors.Is(err, repo.ErrRejected) {
			return err
		}
		if err := repo.DropLastCommit(ctx, dir); err != nil {
			return err
		}
	}
	return errors.New("the configuration's remote kept moving: try again")
}

func newHubJoinCmd(opts *options) *cobra.Command {
	var address string
	c := &cobra.Command{
		Use:   "join --address <url>",
		Short: "Add this device to the network's hubs",
		Long: "It records this device, the address it answers at and its public key in " + hubFileName +
			", commits and pushes. Run `hub serve` here too. Sentinels connect to the hubs they were " +
			"deployed with: run `sentinel deploy` again for each machine so they reach this one as well. " +
			"`hub deploy` does all of it on another machine.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkHubURL(address); err != nil {
				return err
			}
			if err := checkPlainHTTP(address); err != nil {
				return err
			}
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			_, state, err := deviceState()
			if err != nil {
				return err
			}
			stateDir, err := device.Dir()
			if err != nil {
				return err
			}
			key, err := device.PublicKey(stateDir)
			if err != nil {
				return err
			}
			me := deviceName(state)
			entry := hubEntry{Name: me, Address: address, Key: key, Since: now().UTC()}
			if err := updateHubs(cmd.Context(), dir, "chore(config): add hub "+me, func(f *hubFile) error {
				f.put(entry)
				return nil
			}); err != nil {
				return err
			}
			cmd.Printf("%s is a hub now, at %s.\n", me, address)
			if config.IsSplit(dir) {
				cmd.Printf("Start `hub serve` here, then run `devmachine config sync`: it gives the hub %s.\n", config.PrivateFileName)
			}
			return nil
		},
	}
	c.Flags().StringVar(&address, "address", "", "the URL sentinels and clients reach this hub at")
	_ = c.MarkFlagRequired("address")
	return c
}

func newHubLeaveCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "leave [name]",
		Short: "Take a hub out of the list, this device's by default",
		Long: "It changes only " + hubFileName + ": stop the hub's `hub serve` (or `hub undeploy` it), " +
			"and run `sentinel deploy` again so sentinels stop trying it.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			name := ""
			if len(args) == 1 {
				name = args[0]
			} else {
				_, state, err := deviceState()
				if err != nil {
					return err
				}
				name = deviceName(state)
			}
			if err := updateHubs(cmd.Context(), dir, "chore(config): remove hub "+name, func(f *hubFile) error {
				if !f.remove(name) {
					return fmt.Errorf("no hub named %q in %s", name, hubFileName)
				}
				return nil
			}); err != nil {
				return err
			}
			cmd.Printf("%s is no longer a hub.\n", name)
			return nil
		},
	}
}

func newHubStatusCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "The network's hubs, and whether each answers this device",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			f, err := readHubs(dir)
			if err != nil {
				return err
			}
			type row struct {
				hubEntry
				Answers bool   `json:"answers"`
				Error   string `json:"error,omitempty"`
			}
			rows := make([]row, 0, len(f.Hubs))
			for _, h := range f.Hubs {
				r := row{hubEntry: h}
				ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
				resp, err := signedGetAt(ctx, h.Address, "/v1/health")
				cancel()
				if err == nil {
					r.Answers = resp.StatusCode == 200
					if !r.Answers {
						r.Error = resp.Status
					}
					resp.Body.Close()
				} else {
					r.Error = err.Error()
				}
				rows = append(rows, r)
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]any{"hubs": rows})
			}
			if len(rows) == 0 {
				cmd.Println("No hub yet. `devmachine hub deploy <machine>` runs one on a machine, `hub join` on this device.")
				return nil
			}
			for _, r := range rows {
				state := "answers"
				if !r.Answers {
					state = "does not answer: " + r.Error
				}
				cmd.Printf("%s  %s  %s\n", r.Name, r.Address, state)
			}
			return nil
		},
	}
}

func newHubSyncCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "sync",
		Short: "Pull and push the configuration's repository once, as `hub serve --git-sync` does",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			s, err := repo.InStep(cmd.Context(), dir)
			if err != nil {
				return err
			}
			cmd.Printf("pulled %d, pushed %d\n", s.Pulled, s.Pushed)
			return nil
		},
	}
}

// keepRepoInStep runs repo.InStep every interval. A failure is reported and
// tried again next time: the hub keeps serving either way.
//
// after runs at the end of each round, and a value on now starts a round
// early.
func keepRepoInStep(ctx context.Context, dir string, every time.Duration, log io.Writer, now <-chan struct{}, after func()) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if repo.IsRepo(dir) {
			if s, err := repo.InStep(ctx, dir); err != nil && ctx.Err() == nil {
				fmt.Fprintf(log, "keeping the configuration in step: %v\n", err)
			} else if s.Pulled+s.Pushed > 0 {
				fmt.Fprintf(log, "configuration: pulled %d, pushed %d\n", s.Pulled, s.Pushed)
			}
		}
		if after != nil {
			after()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-now:
		}
	}
}
