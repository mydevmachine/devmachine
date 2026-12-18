package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// hubFileName records, in the configuration's repository, which device is
// the hub. The repository's remote is the referee: only one push can win.
const hubFileName = "hub.yml"

// beforeHubPush runs between a takeover's commit and its push. Tests use it
// to let another device push first.
var beforeHubPush = func() {}

type hubHolder struct {
	Active  string    `yaml:"active" json:"active"`
	Since   time.Time `yaml:"since" json:"since"`
	Address string    `yaml:"address,omitempty" json:"address,omitempty"`
	// Key is the hub's public key, which sentinels pin to run only what it signed.
	Key string `yaml:"key,omitempty" json:"key,omitempty"`
}

func readHubHolder(dir string) (hubHolder, bool, error) {
	var h hubHolder
	body, err := os.ReadFile(filepath.Join(dir, hubFileName))
	if errors.Is(err, os.ErrNotExist) {
		return h, false, nil
	}
	if err != nil {
		return h, false, fmt.Errorf("reading %s: %w", hubFileName, err)
	}
	if err := yaml.Unmarshal(body, &h); err != nil {
		return h, false, fmt.Errorf("parsing %s: %w", hubFileName, err)
	}
	return h, h.Active != "", nil
}

func newHubTakeoverCmd(opts *options) *cobra.Command {
	var address string
	c := &cobra.Command{
		Use:   "takeover",
		Short: "Make this device the network's hub, unless another device just did",
		Long: "It brings the configuration up to date with its remote, records this device as the hub " +
			"in " + hubFileName + ", commits and pushes. Two devices taking over at once both commit, but " +
			"only one push is a fast-forward: the other is refused, takes its commit back and says who " +
			"won. Sentinels keep the address they were deployed with: run `sentinel deploy` again for " +
			"each machine after a takeover.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			_, state, err := deviceState()
			if err != nil {
				return err
			}
			me := deviceName(state)
			stateDir, err := device.Dir()
			if err != nil {
				return err
			}
			key, err := device.PublicKey(stateDir)
			if err != nil {
				return err
			}
			h, err := takeOverHub(cmd.Context(), dir, hubHolder{Active: me, Since: now().UTC(), Address: address, Key: key})
			if errors.Is(err, repo.ErrRejected) {
				return fmt.Errorf("%s took over the hub first, on %s", h.Active, h.Since.Format(time.RFC3339))
			}
			if err != nil {
				return err
			}
			cmd.Printf("%s is the hub now.\n", me)
			return nil
		},
	}
	c.Flags().StringVar(&address, "address", "", "the URL sentinels and clients reach this hub at")
	return c
}

// takeOverHub records holder as the hub. On a refused push it returns the
// holder that won, with repo.ErrRejected.
func takeOverHub(ctx context.Context, dir string, holder hubHolder) (hubHolder, error) {
	if !repo.IsRepo(dir) {
		return hubHolder{}, errors.New("the configuration is not a git repository: `devmachine setup git` makes it one, and a takeover needs its remote")
	}
	clean, err := repo.Clean(ctx, dir)
	if err != nil {
		return hubHolder{}, err
	}
	if !clean {
		return hubHolder{}, repo.ErrDirty
	}
	if _, err := repo.InStep(ctx, dir); err != nil {
		return hubHolder{}, err
	}
	body, err := yaml.Marshal(holder)
	if err != nil {
		return hubHolder{}, fmt.Errorf("encoding %s: %w", hubFileName, err)
	}
	if err := os.WriteFile(filepath.Join(dir, hubFileName), body, 0o644); err != nil {
		return hubHolder{}, fmt.Errorf("writing %s: %w", hubFileName, err)
	}
	if err := repo.Commit(ctx, dir, "chore(config): hub taken over by "+holder.Active); err != nil {
		return hubHolder{}, err
	}
	beforeHubPush()
	err = repo.PushHead(ctx, dir)
	if errors.Is(err, repo.ErrRejected) {
		if derr := repo.DropLastCommit(ctx, dir); derr != nil {
			return hubHolder{}, derr
		}
		if _, serr := repo.InStep(ctx, dir); serr != nil {
			return hubHolder{}, serr
		}
		winner, _, rerr := readHubHolder(dir)
		if rerr != nil {
			return hubHolder{}, rerr
		}
		return winner, repo.ErrRejected
	}
	return holder, err
}

func newHubStatusCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Which device is the hub, as the configuration says",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			h, ok, err := readHubHolder(dir)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]any{"hub": h, "set": ok})
			}
			if !ok {
				cmd.Println("No device has taken over the hub. `devmachine hub takeover` makes this one the hub.")
				return nil
			}
			cmd.Printf("%s is the hub, since %s.\n", h.Active, h.Since.Format(time.RFC3339))
			if h.Address != "" {
				cmd.Printf("It answers at %s.\n", h.Address)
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
func keepRepoInStep(ctx context.Context, dir string, every time.Duration, log io.Writer) {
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
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
