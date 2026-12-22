package commands

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/mydevmachine/devmachine/internal/serve"
	"github.com/spf13/cobra"
)

func newConfigCmd(opts *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect the configuration this run would use",
	}
	cmd.AddCommand(newConfigPathCmd(opts), newConfigShowCmd(opts), newConfigSetCmd(opts), newConfigUnsetCmd(opts),
		newConfigSplitCmd(opts), newConfigJoinCmd(opts), newConfigSyncCmd(opts))
	return cmd
}

func newConfigPathCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "path",
		Short: "Print the configuration directory and the rule that chose it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, source, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), struct {
					Path   string `json:"path"`
					Source string `json:"source"`
				}{dir, string(source)})
			}
			cmd.Printf("%s (from %s)\n", dir, source)
			return nil
		},
	}
}

func newConfigSetCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Change one setting in config.yml: " + strings.Join(config.ChatKeys, ", "),
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return setConfigValue(cmd, opts, args[0], args[1])
		},
	}
}

func newConfigUnsetCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "unset <key>",
		Short: "Take one setting out of config.yml, so its default applies again",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return setConfigValue(cmd, opts, args[0], "")
		},
	}
}

func setConfigValue(cmd *cobra.Command, opts *options, key, value string) error {
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return err
	}
	if value == "" && cmd.Name() == "set" {
		return fmt.Errorf("%s needs a value: `devmachine config unset %s` takes it out", key, key)
	}
	if err := config.SetChat(dir, key, value); err != nil {
		return err
	}
	repo.AutoCommit(cmd.Context(), dir, fmt.Sprintf("chore(config): set %s", key))
	return nil
}

func newConfigShowCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Print the machines and workspaces this run would use",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, found, err := loadConfigIfAny(opts)
			if err != nil {
				return err
			}
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}

			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), asJSON(dir, cfg))
			}
			if !found {
				cmd.Printf("no configuration at %s yet: `devmachine setup` writes it.\n", dir)
				return nil
			}

			for _, m := range cfg.Machines {
				addresses := make([]string, 0, len(m.Hosts))
				for _, h := range m.Hosts {
					addresses = append(addresses, h.Address)
				}
				cmd.Printf("machine %s\n", m.Name)
				cmd.Printf("  hosts      %s\n", strings.Join(addresses, ", "))
				cmd.Printf("  admin      %s\n", m.User)
				cmd.Printf("  port       %d\n", m.Port)
				if m.Key != "" {
					cmd.Printf("  key        %s\n", m.Key)
				}
				if m.AgentKey != "" {
					cmd.Printf("  agent_key  %s\n", m.AgentKey)
				}
				for _, w := range cfg.WorkspacesOn(m.Name) {
					cmd.Printf("  workspace  %s (user %s)\n", w.Name, w.LinuxUser())
				}
			}
			if cfg.Domain != "" {
				cmd.Printf("domain  %s\n", cfg.Domain)
			}
			if cfg.DNSProvider != "" {
				cmd.Printf("dns     %s\n", cfg.DNSProvider)
			}
			return nil
		},
	}
}

// machineJSON and workspaceJSON are the output contract. They are separate
// from the configuration structs so a change to how config.yml is written does
// not silently change what every consumer reads.
type machineJSON struct {
	Name       string    `json:"name"`
	Hosts      []string  `json:"hosts"`
	AdminUser  string    `json:"admin_user"`
	Port       int       `json:"port"`
	Key        string    `json:"key,omitempty"`
	AgentKey   string    `json:"agent_key,omitempty"`
	Workspaces []string  `json:"workspaces"`
	Packages   []string  `json:"packages"`
	Self       bool      `json:"self,omitempty"`
	Location   string    `json:"location"`
	Platform   string    `json:"platform,omitempty"`
	Size       *sizeJSON `json:"size,omitempty"`
	// Access is "administrator" or "account": what devmachine may do there.
	Access string `json:"access"`
}

// sizeJSON is the size create-local gave a VM. Only create-local reports it:
// the configuration does not record it.
type sizeJSON struct {
	CPUs      int `json:"cpus"`
	MemoryGiB int `json:"memory_gib"`
	DiskGiB   int `json:"disk_gib"`
}

type configJSON struct {
	Machines    []machineJSON     `json:"machines"`
	Workspaces  []workspaceJSON   `json:"workspaces"`
	Defaults    defaultsJSON      `json:"defaults"`
	Credentials map[string]string `json:"credentials"`
	Domain      string            `json:"domain,omitempty"`
	DNSProvider string            `json:"dns_provider,omitempty"`
	Chat        config.Chat       `json:"chat"`
}

type defaultsJSON struct {
	Workspace []string `json:"workspace"`
}

// credentialsOrNone keeps a credentials answer an object in the JSON, never
// null.
func credentialsOrNone(answers map[string]string) map[string]string {
	if answers == nil {
		return map[string]string{}
	}
	return answers
}

type workspaceJSON struct {
	Name    string `json:"name"`
	Machine string `json:"machine"`
	User    string `json:"user"`
}

func asJSON(dir string, cfg config.Config) configJSON {
	out := configJSON{
		Machines: []machineJSON{}, Workspaces: []workspaceJSON{},
		Defaults:    defaultsJSON{Workspace: onOrNone(cfg.Defaults.Workspace)},
		Credentials: credentialsOrNone(cfg.Credentials),
		Domain:      cfg.Domain, DNSProvider: cfg.DNSProvider,
		Chat: config.Chat{
			DefaultWorkspace: cfg.ChatWorkspace(), Folder: cfg.ChatFolder(), Harness: cfg.ChatHarness(), MCP: cfg.Chat.MCP,
		},
	}

	for _, m := range cfg.Machines {
		addresses := make([]string, 0, len(m.Hosts))
		for _, h := range m.Hosts {
			addresses = append(addresses, h.Address)
		}
		names := []string{}
		for _, w := range cfg.WorkspacesOn(m.Name) {
			names = append(names, w.Name)
		}
		out.Machines = append(out.Machines, machineJSON{
			Name: m.Name, Hosts: addresses, AdminUser: m.User,
			Port: m.Port, Key: m.Key, AgentKey: m.AgentKey, Workspaces: names,
			Packages: onOrNone(m.Packages), Self: m.Self, Location: m.EffectiveLocation(),
			Platform: knownPlatform(dir, m), Access: accessName(m),
		})
	}

	for _, w := range cfg.Workspaces {
		machine := w.Machine
		if machine == "" && len(cfg.Machines) == 1 {
			machine = cfg.Machines[0].Name
		}
		out.Workspaces = append(out.Workspaces, workspaceJSON{
			Name: w.Name, Machine: machine, User: w.LinuxUser(),
		})
	}
	return out
}

func newConfigSplitCmd(opts *options) *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use:   "split",
		Short: "Move addresses, logins, placement and domains out of config.yml into " + config.PrivateFileName,
		Long: "It moves the private layer of the configuration (each machine's hosts, admin login, port and keys, " +
			"which machine holds each workspace and as which account, routes, the domain and the DNS provider) into " +
			config.PrivateFileName + ", which never goes in git, and leaves config.yml with what is safe to share. " +
			"Without --yes it only shows what would move. `devmachine config join` puts everything back.\n\n" +
			"Fields already committed stay in the repository's history: split a repository nobody else reads, " +
			"or start a fresh one.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			settings := privateSettingKeys(dir, cfg.Packages, everySetting(cfg)...)
			if config.IsSplit(dir) {
				return splitSettings(cmd, opts, dir, settings, yes)
			}
			hubs, err := readHubs(dir)
			if err != nil {
				return err
			}
			body, err := os.ReadFile(filepath.Join(dir, config.FileName))
			if err != nil {
				return err
			}
			moving, err := config.PrivateFields(body)
			if err != nil {
				return err
			}
			if len(moving) == 0 && len(settings) == 0 {
				cmd.Println("config.yml holds no private field: nothing to move.")
				return nil
			}
			cmd.Printf("To %s:\n", config.PrivateFileName)
			for _, f := range moving {
				cmd.Printf("  %s\n", f)
			}
			printSettingsPlan(cmd, settings)
			hubsMove := len(hubs.Hubs) > 0 && hubs.Format < hubFormat
			if hubsMove {
				printHubsPlan(cmd, hubs)
			}
			if !yes {
				if len(hubs.Hubs) > 0 {
					cmd.Println("\nThe hubs would hold them, signed by this device.")
				}
				cmd.Println("\nNothing moved. Run again with --yes to split.")
				return nil
			}
			if len(hubs.Hubs) > 0 {
				if err := hubsHoldPrivate(cmd.Context(), hubs.Hubs); err != nil {
					return err
				}
				if len(settings) > 0 {
					if err := hubsHoldPrivateSettings(cmd.Context(), dir); err != nil {
						return err
					}
				}
				canMove := hubsHoldCapability(cmd.Context(), hubs.Hubs, serve.CapPrivateHubs, errHubTooOldForHubs) == nil
				if hubsMove && !canMove {
					hubsMove = false
					cmd.Println("The hubs' addresses stay in hub.yml until every hub is updated; then run `devmachine config split --yes` again.")
				}
				if _, _, err := principalSigner(dir); err != nil {
					return err
				}
			}
			if err := config.Split(dir, settings...); err != nil {
				return err
			}
			if hubsMove {
				private := hubs
				private.Format = hubFormat
				if err := writeHubs(dir, private); err != nil {
					return err
				}
			}
			if _, err := loadConfig(opts); err != nil {
				return fmt.Errorf("the split configuration does not load, put it back with `devmachine config join`: %w", err)
			}
			if len(hubs.Hubs) > 0 {
				// The hubs hold it before the repository loses it: a hub that
				// pulled the split first would have nothing to go with it.
				if err := splitToEveryHub(cmd, dir, hubs.Hubs); err != nil {
					if hubsMove {
						if herr := writeHubs(dir, hubs); herr != nil {
							return fmt.Errorf("%w; and putting the hubs' addresses back in %s failed, so %s is kept: %v", err, hubFileName, config.PrivateFileName, herr)
						}
					}
					if jerr := config.Join(dir); jerr != nil {
						return fmt.Errorf("%w; and putting %s back failed: %v", err, config.FileName, jerr)
					}
					return fmt.Errorf("nothing was split: %w", err)
				}
			}
			repo.AutoCommit(cmd.Context(), dir, "chore(config): split the private layer into "+config.PrivateFileName)
			if len(hubs.Hubs) > 0 {
				cmd.Printf("\nSplit. The hubs hold %s, signed by this device. Run `devmachine hub sync` to push the repository and finish: until then "+
					"the hubs use the configuration as it was. Every other computer runs `devmachine hub sync` and then "+
					"`devmachine config sync`.\n", config.PrivateFileName)
			} else {
				cmd.Printf("\nSplit. %s stays on this computer and out of git; back it up.\n", config.PrivateFileName)
			}
			if repo.IsRepo(dir) {
				cmd.Println("What was committed before is still in the repository's history.")
			}
			return nil
		},
	}
	c.Flags().BoolVar(&yes, "yes", false, "move the fields, not only show them")
	return c
}

// printSettingsPlan names the package settings a split moves.
func printSettingsPlan(cmd *cobra.Command, settings []string) {
	if len(settings) == 0 {
		return
	}
	cmd.Println("And the package settings their packages call private, on every machine and workspace:")
	for _, k := range settings {
		cmd.Printf("  %s\n", k)
	}
}

// splitSettings moves into the private layer of a split configuration what
// it does not hold yet: the package settings of a package that learned to
// call a setting private after the split, and the hubs' addresses.
func splitSettings(cmd *cobra.Command, opts *options, dir string, settings []string, yes bool) error {
	moving, err := newPrivateSettings(dir, settings)
	if err != nil {
		return err
	}
	hubs, err := readHubs(dir)
	if err != nil {
		return err
	}
	hubsMove := len(hubs.Hubs) > 0 && hubs.Format < hubFormat
	if len(moving) == 0 && !hubsMove {
		return errors.New("the configuration is already split")
	}
	cmd.Printf("The configuration is split. To %s:\n", config.PrivateFileName)
	printSettingsPlan(cmd, moving)
	if hubsMove {
		printHubsPlan(cmd, hubs)
	}
	if !yes {
		cmd.Println("\nNothing moved. Run again with --yes to move them.")
		return nil
	}
	if len(hubs.Hubs) > 0 {
		if len(moving) > 0 {
			if err := hubsHoldPrivateSettings(cmd.Context(), dir); err != nil {
				return err
			}
		}
		if hubsMove {
			if err := hubsHoldCapability(cmd.Context(), hubs.Hubs, serve.CapPrivateHubs, errHubTooOldForHubs); err != nil {
				return err
			}
		}
		if _, _, err := principalSigner(dir); err != nil {
			return err
		}
	}
	if len(moving) > 0 {
		if err := config.AddPrivateSettings(dir, moving...); err != nil {
			return err
		}
	}
	if hubsMove {
		private := hubs
		private.Format = hubFormat
		if err := writeHubs(dir, private); err != nil {
			return err
		}
	}
	if _, err := loadConfig(opts); err != nil {
		return fmt.Errorf("the configuration does not load after the move: %w", err)
	}
	if len(hubs.Hubs) > 0 {
		// The hubs hold what moved before git takes it from config.yml and
		// hub.yml.
		if err := splitToEveryHub(cmd, dir, hubs.Hubs); err != nil {
			if hubsMove {
				_ = writeHubs(dir, hubs)
			}
			return fmt.Errorf("%w\nnothing was committed: run `devmachine config sync`, then this again", err)
		}
	}
	repo.AutoCommit(cmd.Context(), dir, "chore(config): move private settings and hub addresses into "+config.PrivateFileName)
	if len(hubs.Hubs) > 0 {
		cmd.Println("\nMoved. Run `devmachine hub sync` to push the repository.")
	} else {
		cmd.Printf("\nMoved. %s stays on this computer and out of git; back it up.\n", config.PrivateFileName)
	}
	if repo.IsRepo(dir) {
		cmd.Println("What was committed before is still in the repository's history.")
	}
	return nil
}

// printHubsPlan names the hubs whose addresses leave hub.yml.
func printHubsPlan(cmd *cobra.Command, f hubFile) {
	cmd.Println("And the address of each hub, out of hub.yml:")
	for _, h := range f.Hubs {
		cmd.Printf("  %s\n", h.Name)
	}
}

func newConfigJoinCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "join",
		Short: "Put " + config.PrivateFileName + " back into config.yml",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			// The hubs' addresses go back in hub.yml before private.yml goes.
			if hubs, err := readHubs(dir); err != nil {
				return err
			} else if hubs.Format >= hubFormat {
				hubs.Format = hubFormatAddress
				if err := writeHubs(dir, hubs); err != nil {
					return err
				}
				if err := config.DropPrivateHubs(dir); err != nil {
					return err
				}
			}
			if err := config.Join(dir); err != nil {
				return err
			}
			repo.AutoCommit(cmd.Context(), dir, "chore(config): join the private layer back into config.yml")
			cmd.Println("Joined: config.yml holds the whole configuration again.")
			return nil
		},
	}
}
