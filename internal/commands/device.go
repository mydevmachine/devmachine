package commands

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
)

// hostname is swapped in tests.
var hostname = os.Hostname

func newDeviceCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "device",
		Short: "This computer as one device of the network: its name, its key, and which machine it is",
		Long: "What belongs to this computer and never to the shared configuration lives in its own " +
			"state directory ($" + device.EnvVar + ", then $XDG_STATE_HOME/devmachine, then " +
			"~/.local/state/devmachine): the name it goes by, its key, and which machine of the " +
			"configuration it is. Two computers can then share one configuration without either " +
			"one claiming to be the other.",
	}
	c.AddCommand(newDeviceShowCmd(opts), newDeviceSelfCmd(opts), newDeviceNameCmd(), newDeviceJoinCmd(opts))
	return c
}

type deviceInfo struct {
	Name        string `json:"name"`
	Self        string `json:"self"`
	SelfFrom    string `json:"self_from"`
	PublicKey   string `json:"public_key"`
	Fingerprint string `json:"fingerprint"`
	StateDir    string `json:"state_dir"`
}

func newDeviceShowCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Print this device's name, which machine it is, and its public key",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := device.Dir()
			if err != nil {
				return err
			}
			state, err := device.Load(dir)
			if err != nil {
				return err
			}
			signer, err := device.Key(dir)
			if err != nil {
				return err
			}
			info := deviceInfo{
				Name:        deviceName(state),
				PublicKey:   strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))),
				Fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
				StateDir:    dir,
			}
			info.Self, info.SelfFrom = selfOf(opts, state)
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), info)
			}
			self := info.Self
			if self == "" {
				self = "none"
			}
			cmd.Printf("name:         %s\nmachine:      %s (%s)\nfingerprint:  %s\nkey:          %s\nstate:        %s\n",
				info.Name, self, info.SelfFrom, info.Fingerprint, info.PublicKey, info.StateDir)
			return nil
		},
	}
}

// selfOf says which machine this computer is, and who said so.
func selfOf(opts *options, state device.State) (string, string) {
	if state.Self != nil {
		return *state.Self, "device file"
	}
	cfg, ok, err := loadConfigIfAny(opts)
	if err != nil || !ok {
		return "", "nobody"
	}
	for _, m := range cfg.Machines {
		if m.Self {
			return m.Name, config.FileName
		}
	}
	return "", "nobody"
}

func newDeviceSelfCmd(opts *options) *cobra.Command {
	var none bool
	c := &cobra.Command{
		Use:   "self [machine]",
		Short: "Say which machine of the configuration this computer is, or --none",
		Long: "The configuration's `self: true` is shared by every device that holds it, so on a " +
			"second computer it names the wrong one. This writes the answer in this computer's " +
			"device file instead, which wins over the configuration and is never committed.\n\n" +
			"The machine may keep its hosts: the other devices still reach it through them.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if none == (len(args) == 1) {
				return errors.New("name a machine, or say --none")
			}
			value := ""
			if !none {
				cfg, err := loadConfig(opts)
				if err != nil {
					return err
				}
				if _, err := cfg.Machine(args[0]); err != nil {
					return err
				}
				value = args[0]
			}
			dir, err := device.Dir()
			if err != nil {
				return err
			}
			state, err := device.Load(dir)
			if err != nil {
				return err
			}
			state.Self = &value
			if err := device.Save(dir, state); err != nil {
				return err
			}
			if none {
				cmd.Println("This computer is no machine of the configuration.")
			} else {
				cmd.Printf("This computer is %s.\n", value)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&none, "none", false, "this computer is no machine of the configuration")
	return c
}

func newDeviceNameCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "name <name>",
		Short: "Set the name this device goes by in the network's auth file",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := device.Dir()
			if err != nil {
				return err
			}
			state, err := device.Load(dir)
			if err != nil {
				return err
			}
			state.Name = args[0]
			if err := device.Save(dir, state); err != nil {
				return err
			}
			cmd.Printf("This device is %s.\n", args[0])
			return nil
		},
	}
}

// deviceName is the device file's name, or the host name before the first dot.
func deviceName(state device.State) string {
	if state.Name != "" {
		return state.Name
	}
	name, err := hostname()
	if err != nil || name == "" {
		return "device"
	}
	name, _, _ = strings.Cut(name, ".")
	return strings.ToLower(name)
}

func deviceState() (string, device.State, error) {
	dir, err := device.Dir()
	if err != nil {
		return "", device.State{}, err
	}
	state, err := device.Load(dir)
	if err != nil {
		return "", device.State{}, fmt.Errorf("reading this device's state: %w", err)
	}
	return dir, state, nil
}
