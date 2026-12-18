package commands

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/spf13/cobra"
)

// now is swapped in tests.
var now = time.Now

func newAuthCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "auth",
		Short: "The devices this network trusts, by their keys",
		Long: "The hub answers a device only when its key is in " + auth.FileName + ", in the " +
			"configuration directory. A principal operates the network; a sentinel answers for the " +
			"one machine it runs on. The file holds public keys only and is committed like the rest " +
			"of the configuration, so whoever can write to the configuration's repository decides " +
			"who is trusted.",
	}
	c.AddCommand(newAuthListCmd(opts), newAuthAddCmd(opts), newAuthRemoveCmd(opts), newAuthJoinCmd(opts))
	return c
}

type authRow struct {
	Name        string    `json:"name"`
	Role        auth.Role `json:"role"`
	Fingerprint string    `json:"fingerprint"`
	Added       time.Time `json:"added"`
}

func newAuthListCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "The trusted devices",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			f, err := auth.Read(dir)
			if err != nil {
				return err
			}
			rows := make([]authRow, 0, len(f.Devices))
			for _, d := range f.Devices {
				fp, err := d.Fingerprint()
				if err != nil {
					fp = "(broken key)"
				}
				rows = append(rows, authRow{d.Name, d.Role, fp, d.Added})
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]any{"devices": rows})
			}
			if len(rows) == 0 {
				cmd.Println("No device is trusted yet. `devmachine auth join` adds this one.")
				return nil
			}
			for _, r := range rows {
				cmd.Printf("%-24s %-10s %s\n", r.Name, r.Role, r.Fingerprint)
			}
			return nil
		},
	}
}

func newAuthAddCmd(opts *options) *cobra.Command {
	var (
		role string
		key  string
	)
	c := &cobra.Command{
		Use:   "add <name>",
		Short: "Trust another device's key: what its `devmachine device show` prints",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			line, err := readKeyArg(key)
			if err != nil {
				return err
			}
			return trustDevice(cmd, opts, auth.Device{Name: args[0], Role: auth.Role(role), Key: line, Added: now().UTC()})
		},
	}
	c.Flags().StringVar(&role, "role", string(auth.Principal), "principal or sentinel")
	c.Flags().StringVar(&key, "key", "", "the public key, as one authorized_keys line or a file holding it")
	_ = c.MarkFlagRequired("key")
	return c
}

func newAuthRemoveCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "rm <name>",
		Short: "Stop trusting a device",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			f, err := auth.Read(dir)
			if err != nil {
				return err
			}
			if !f.Remove(args[0]) {
				return fmt.Errorf("no device named %s is trusted", args[0])
			}
			if err := auth.Write(dir, f); err != nil {
				return err
			}
			repo.AutoCommit(cmd.Context(), dir, "chore(config): stop trusting device "+args[0])
			cmd.Printf("%s is no longer trusted.\n", args[0])
			return nil
		},
	}
}

func newAuthJoinCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "join",
		Short: "Trust this device as a principal of the network",
		Long: "It adds this computer's key, as `device show` prints it, as a principal. Writing to " +
			"the configuration is what proves you may: on a new computer, clone the configuration's " +
			"repository first. From another device, `devmachine auth add` does the same with the key " +
			"this one shows.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			stateDir, state, err := deviceState()
			if err != nil {
				return err
			}
			line, err := device.PublicKey(stateDir)
			if err != nil {
				return err
			}
			return trustDevice(cmd, opts, auth.Device{Name: deviceName(state), Role: auth.Principal, Key: line, Added: now().UTC()})
		},
	}
}

func trustDevice(cmd *cobra.Command, opts *options, d auth.Device) error {
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return err
	}
	f, err := auth.Read(dir)
	if err != nil {
		return err
	}
	if err := f.Add(d); err != nil {
		return err
	}
	if err := auth.Write(dir, f); err != nil {
		return err
	}
	repo.AutoCommit(cmd.Context(), dir, fmt.Sprintf("chore(config): trust %s %s", d.Role, d.Name))
	cmd.Printf("%s is trusted as a %s.\n", d.Name, d.Role)
	return nil
}

func readKeyArg(value string) (string, error) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "ssh-") || strings.HasPrefix(value, "ecdsa-") {
		return value, nil
	}
	body, err := os.ReadFile(value)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%q is neither a public key nor a file", value)
	}
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", value, err)
	}
	return strings.TrimSpace(string(body)), nil
}
