package commands

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/facts"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/repo"
)

func newMachinesReplaceCmd(opts *options) *cobra.Command {
	var s setupOptions

	c := &cobra.Command{
		Use:   "replace <name>",
		Short: "Put a new server in place of a machine, keeping its name, workspaces and packages",
		Long: "For the day a server dies, or is rebuilt from scratch: the new one answers at a new " +
			"address, with a new host key and only a root password, and everything else stays as the " +
			"configuration says.\n\n" +
			"It runs the same bootstrap as `machines add`: it trusts the new host key (--fingerprint, " +
			"or asked), logs in with the machine's key or, once, with the password, proves the key, " +
			"turns password login off and installs Ansible. Only then does it write the new address " +
			"and host key. The machine's workspaces, packages, settings and published apps are left " +
			"exactly as they are, so `devmachine sync --machine <name>` builds the same machine again.\n\n" +
			"A private address such as tailscale:<name> stays in the list: it answers again once the " +
			"new server joins that network.\n\n" +
			"After it: `sync`, then `credentials push` for the secrets this computer keeps, and the " +
			"logins `doctor` lists as missing.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			return runMachinesReplace(cmd.Context(), dir, cmd.InOrStdin(), cmd.OutOrStdout(), args[0], s)
		},
	}
	c.Flags().StringVar(&s.address, "address", "", "the new server's address (required)")
	c.Flags().IntVar(&s.port, "port", 0, "the new server's SSH port (default: the machine's own)")
	c.Flags().StringVar(&s.fingerprint, "fingerprint", "",
		"the new host key fingerprint (SHA256:…), checked through another channel; left out, it is shown and asked")
	c.Flags().BoolVar(&s.passwordStdin, "password-stdin", false,
		"read the admin password from stdin, used once to install the key")
	addPrerequisiteFlags(c, &s)
	_ = c.MarkFlagRequired("address")
	return c
}

// runMachinesReplace bootstraps a new server under an existing machine's
// name. Nothing in config.yml or known_hosts changes until the key is proved,
// so a failed run leaves the configuration pointing where it pointed.
func runMachinesReplace(ctx context.Context, dir string, in io.Reader, out io.Writer, name string,
	opts setupOptions) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	old, err := cfg.Machine(name)
	if err != nil {
		return err
	}
	if err := requireAdministrator(old, "take a new server over under its name, which hardens it and installs Ansible",
		"`devmachine machines rm "+name+"` and `machines add --access account` for the new server"); err != nil {
		return err
	}
	if old.Self {
		return fmt.Errorf("%s is this computer, which has no address to replace", name)
	}
	if !remote.Literal(opts.address) {
		return fmt.Errorf("--address %q: give the address the new server answers at now, such as its "+
			"public IP; a private-network entry stays in the list on its own", opts.address)
	}

	m := old
	m.Hosts = nil
	for _, h := range replacedHosts(old.Hosts, opts.address) {
		m.Hosts = append(m.Hosts, config.Host{Address: h})
	}
	if opts.port != 0 {
		m.Port = opts.port
	}
	// Only the new address is dialled: the old one is the server that died,
	// and a private entry may still name it.
	dial := m
	dial.Hosts = []config.Host{{Address: opts.address}}

	var password passwordSource
	if opts.passwordStdin {
		given, err := readPasswordStdin(in)
		if err != nil {
			return err
		}
		password = givenPassword(given)
		in = strings.NewReader("")
	}
	r := bufio.NewReader(in)
	if password == nil {
		password = askingPassword(r, in, out)
	}

	staging, err := os.MkdirTemp("", "devmachine-replace-")
	if err != nil {
		return fmt.Errorf("making a place to hold the new host key until the server is proved: %w", err)
	}
	defer func() { _ = os.RemoveAll(staging) }()
	dial.KnownHostsFile = filepath.Join(staging, config.KnownHostsFileName)
	if opts.fingerprint != "" {
		err = trustExpected(ctx, out, dial, opts.fingerprint)
	} else {
		err = trustFirstContact(ctx, r, out, dial)
	}
	if err != nil {
		return err
	}

	keyArg := old.KeyPath()
	if keyArg == "" && old.AgentKey != "" {
		return errors.New("this machine logs in with a key the SSH agent holds; replace it with " +
			"`machines rm` and `machines add --key agent:<fingerprint>` instead")
	}
	key, err := keyFromFlag(out, dir, name, keyArg)
	if err != nil {
		return err
	}

	// The facts belong to the server that died. The bootstrap records the new
	// one's as it goes, so they are cleared first, and put back if the run
	// fails: until it succeeds, the configuration still points at the old one.
	previous, hadFacts, err := facts.Load(dir, name)
	if err != nil {
		return err
	}
	if err := facts.Remove(dir, name); err != nil {
		return err
	}
	succeeded := false
	defer func() {
		if succeeded {
			return
		}
		_ = facts.Remove(dir, name)
		if hadFacts {
			_, _ = facts.Save(dir, name, previous)
		}
	}()
	prep, err := newAnsiblePrep(dir, cfg.Packages, r, in, opts, func(pkg string) error {
		_, err := addMachinePackage(dir, name, pkg)
		return err
	})
	if err != nil {
		return err
	}
	login := passwordLogin{keep: old.PasswordLoginKeep}
	if _, err := bootstrap(ctx, out, dir, dial, key, login, password, prep, nil); err != nil {
		return err
	}

	trusted := filepath.Join(dir, config.KnownHostsFileName)
	if err := keepHostKey(dial, trusted); err != nil {
		return err
	}
	addresses := make([]string, 0, len(m.Hosts))
	for _, h := range m.Hosts {
		addresses = append(addresses, h.Address)
	}
	if err := config.SetMachineHosts(dir, name, addresses); err != nil {
		return err
	}
	if m.Port != old.Port {
		if err := config.SetMachinePort(dir, name, m.Port); err != nil {
			return err
		}
	}
	succeeded = true
	repo.AutoCommit(ctx, dir, "chore(config): replace machine "+name)

	if updated, err := config.Load(dir); err == nil {
		if err := refreshAliases(updated, out); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "\n%s now points at %s. Its workspaces, packages and settings are unchanged.\n",
		name, opts.address)
	fmt.Fprintf(out, "Next:\n"+
		"  devmachine sync --machine %[1]s          build it again from the configuration\n"+
		"  devmachine credentials push --machine %[1]s   deliver the secrets this computer keeps\n"+
		"  devmachine doctor --machine %[1]s        list the logins to do again\n", name)
	return nil
}

// replacedHosts is the machine's address list with every address ssh dials as
// written swapped for the new one, in the place of the first. Private-network
// entries (tailscale:<name> and the like) stay where they were.
func replacedHosts(old []config.Host, address string) []string {
	var out []string
	placed := false
	for _, h := range old {
		if !remote.Literal(h.Address) {
			out = append(out, h.Address)
			continue
		}
		if !placed {
			out = append(out, address)
			placed = true
		}
	}
	if !placed {
		out = append(out, address)
	}
	return out
}
