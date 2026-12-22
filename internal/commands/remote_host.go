package commands

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/dns"
	"github.com/mydevmachine/devmachine/internal/hostkeys"
	"github.com/mydevmachine/devmachine/internal/provision"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

const (
	remotePackage     = "devmachine-remote"
	remoteGatePackage = "devmachine-remote-gate"
	remoteGateSetting = remoteGatePackage + ".remotes"
	// remoteConfigDir is where a Remote keeps its copy of the configuration,
	// under its account's home. The package starts `remote serve` on it.
	remoteConfigDir = ".config/devmachine-remote/config"
)

// remoteStatus is what a Remote says about itself.
type remoteStatus struct {
	Version   string `json:"version"`
	Port      int    `json:"port"`
	Running   bool   `json:"running"`
	PublicKey string `json:"public_key"`
	Tailnet   struct {
		Name      string   `json:"name"`
		Addresses []string `json:"addresses"`
	} `json:"tailnet"`
	Configured bool     `json:"configured"`
	Clients    []string `json:"clients"`
	Problem    string   `json:"problem,omitempty"`
}

// askRemote calls the Remote's own package on its account and returns what
// it printed. A seam, so a test answers for the machine.
var askRemote = func(ctx context.Context, opts *options, host config.Workspace, args ...string) (string, error) {
	cfg, err := loadConfig(opts)
	if err != nil {
		return "", err
	}
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return "", err
	}
	m, _, err := cfg.MachineFor(host.Name)
	if err != nil {
		return "", err
	}
	client, _, err := dialMux(ctx, m, host.LinuxUser())
	if err != nil {
		return "", err
	}
	defer client.Close()
	base, err := provision.Base(m)
	if err != nil {
		return "", err
	}
	ext, err := dns.Any(dir, m.Name, host.Name, base, remotePackage, client)
	if err != nil {
		return "", err
	}
	var out, errOut bytes.Buffer
	if err := ext.Call(ctx, args, &out, &errOut); err != nil {
		if said := strings.TrimSpace(errOut.String()); said != "" {
			return "", errors.New(strings.TrimPrefix(said, remotePackage+": "))
		}
		return "", explainHostKey(ctx, m, err)
	}
	return out.String(), nil
}

// sendRemoteConfig unpacks an archive into the Remote's configuration folder.
// A seam for the same reason.
var sendRemoteConfig = func(ctx context.Context, opts *options, host config.Workspace, archive []byte) error {
	cfg, err := loadConfig(opts)
	if err != nil {
		return err
	}
	m, _, err := cfg.MachineFor(host.Name)
	if err != nil {
		return err
	}
	client, _, err := dialMux(ctx, m, host.LinuxUser())
	if err != nil {
		return err
	}
	defer client.Close()
	// Under sh and with no single quote inside, so the account's login shell,
	// which can be fish, hands it over as one word.
	script := `sh -c 'umask 077; mkdir -p "$HOME/` + remoteConfigDir + `" && tar -xzf - -C "$HOME/` + remoteConfigDir + `"'`
	if _, err := client.RunInput(ctx, script, bytes.NewReader(archive)); err != nil {
		return fmt.Errorf("sending the configuration to %s: %w", host.Name, explainHostKey(ctx, m, err))
	}
	return nil
}

// remoteHost is the workspace that is the Remote: the one the package is on.
func remoteHost(cfg config.Config, name string) (config.Workspace, error) {
	var hosts []config.Workspace
	for _, w := range cfg.Workspaces {
		if slices.Contains(w.Packages, remotePackage) {
			hosts = append(hosts, w)
		}
	}
	if name != "" {
		for _, w := range hosts {
			if w.Name == name {
				return w, nil
			}
		}
		return config.Workspace{}, fmt.Errorf("%q is not a Remote: no workspace of that name has the %s package", name, remotePackage)
	}
	switch len(hosts) {
	case 0:
		return config.Workspace{}, fmt.Errorf("no Remote is set up. Make a workspace for it on a computer that stays on, "+
			"such as `devmachine workspaces new devmachine-remote --machine <machine> --packages %s`, then sync that machine", remotePackage)
	case 1:
		return hosts[0], nil
	}
	names := make([]string, len(hosts))
	for i, w := range hosts {
		names[i] = w.Name
	}
	return config.Workspace{}, fmt.Errorf("several Remotes are set up (%s): say which with --remote", strings.Join(names, ", "))
}

func readRemoteStatus(ctx context.Context, opts *options, host config.Workspace) (remoteStatus, error) {
	out, err := askRemote(ctx, opts, host, "status")
	if err != nil {
		return remoteStatus{}, err
	}
	var s remoteStatus
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		return remoteStatus{}, fmt.Errorf("reading what %s said about itself: %w", host.Name, err)
	}
	return s, nil
}

// gateRemote is one entry of a workspace's devmachine-remote-gate.remotes.
type gateRemote struct {
	Name string `json:"name" yaml:"name"`
	Key  string `json:"key" yaml:"key"`
	From string `json:"from" yaml:"from"`
}

// gateRemotes reads the Remotes a workspace lets in. An entry that is not a
// mapping of strings is dropped: `workspaces edit` would have refused it.
func gateRemotes(w config.Workspace) []gateRemote {
	list, _ := w.Settings[remoteGateSetting].([]any)
	var out []gateRemote
	for _, item := range list {
		fields, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := fields["name"].(string)
		key, _ := fields["key"].(string)
		from, _ := fields["from"].(string)
		out = append(out, gateRemote{Name: name, Key: key, From: from})
	}
	return out
}

func letsIn(w config.Workspace, remoteName string) bool {
	if !slices.Contains(w.Packages, remoteGatePackage) {
		return false
	}
	return slices.ContainsFunc(gateRemotes(w), func(r gateRemote) bool { return r.Name == remoteName })
}

// reducedConfig is the configuration a Remote is given: the workspaces that
// let it in and the machines they are on, with how to reach them and nothing
// else. It never learns the machines it cannot reach, nor what is installed
// on the ones it can.
func reducedConfig(cfg config.Config, remoteName string) config.Config {
	var out config.Config
	on := map[string]bool{}
	for _, w := range cfg.Workspaces {
		if !letsIn(w, remoteName) {
			continue
		}
		machine := machineNameOf(cfg, w)
		on[machine] = true
		out.Workspaces = append(out.Workspaces, config.Workspace{Name: w.Name, Machine: machine, User: w.User})
	}
	for _, m := range cfg.Machines {
		if on[m.Name] {
			out.Machines = append(out.Machines, config.Machine{
				Name: m.Name, Hosts: m.Hosts, User: m.User, Port: m.Port, Location: m.Location, Access: m.Access,
			})
		}
	}
	return out
}

// remoteArchive packs the reduced configuration and the host keys of its
// machines, so the Remote checks each machine against the key you trusted and
// never has to trust one on its own.
func remoteArchive(dir string, reduced config.Config) ([]byte, error) {
	body, err := yaml.Marshal(reduced)
	if err != nil {
		return nil, fmt.Errorf("writing the Remote's configuration: %w", err)
	}
	if len(reduced.Machines) == 0 {
		body = []byte("machines: []\n")
	}

	scratch, err := os.MkdirTemp("", "devmachine-remote-")
	if err != nil {
		return nil, fmt.Errorf("making a place for the host keys: %w", err)
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	mine, err := hostkeys.Open(filepath.Join(dir, config.KnownHostsFileName))
	if err != nil {
		return nil, err
	}
	theirs, err := hostkeys.Open(filepath.Join(scratch, config.KnownHostsFileName))
	if err != nil {
		return nil, err
	}
	for _, m := range reduced.Machines {
		port := m.Port
		if port == 0 {
			port = 22
		}
		key, err := mine.Key(m.Name, port)
		if err != nil {
			return nil, fmt.Errorf("machine %q has no host key you trusted, so the Remote could not check it: "+
				"run `devmachine machines trust %s` first", m.Name, m.Name)
		}
		if err := theirs.Put(m.Name, port, key); err != nil {
			return nil, err
		}
	}
	known, err := os.ReadFile(filepath.Join(scratch, config.KnownHostsFileName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("reading the host keys: %w", err)
	}

	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, f := range []struct {
		name string
		data []byte
	}{{config.FileName, body}, {config.KnownHostsFileName, known}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o600, Size: int64(len(f.data)), ModTime: time.Now()}); err != nil {
			return nil, fmt.Errorf("packing %s: %w", f.name, err)
		}
		if _, err := tw.Write(f.data); err != nil {
			return nil, fmt.Errorf("packing %s: %w", f.name, err)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("packing the configuration: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("packing the configuration: %w", err)
	}
	return buf.Bytes(), nil
}

// pushRemoteConfig sends the Remote the workspaces that let it in, and says
// which they are.
func pushRemoteConfig(cmd *cobra.Command, opts *options, host config.Workspace) error {
	cfg, err := loadConfig(opts)
	if err != nil {
		return err
	}
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return err
	}
	reduced := reducedConfig(cfg, host.Name)
	archive, err := remoteArchive(dir, reduced)
	if err != nil {
		return err
	}
	if err := sendRemoteConfig(cmd.Context(), opts, host, archive); err != nil {
		return err
	}
	if opts.format == formatJSON {
		return nil
	}
	if len(reduced.Workspaces) == 0 {
		cmd.Printf("%s now reaches no workspace.\n", host.Name)
		return nil
	}
	names := make([]string, len(reduced.Workspaces))
	for i, w := range reduced.Workspaces {
		names[i] = w.Name
	}
	cmd.Printf("%s now knows %s.\n", host.Name, strings.Join(names, ", "))
	return nil
}

func newRemoteStatusCmd(opts *options, remoteName *string) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Whether the Remote is up, where it answers, and which workspaces and clients it has",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			host, err := remoteHost(cfg, *remoteName)
			if err != nil {
				return err
			}
			s, err := readRemoteStatus(cmd.Context(), opts, host)
			if err != nil {
				return err
			}
			var reach []string
			for _, w := range reducedConfig(cfg, host.Name).Workspaces {
				reach = append(reach, w.Name)
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), struct {
					Remote  string `json:"remote"`
					Machine string `json:"machine"`
					URL     string `json:"url"`
					remoteStatus
					Workspaces []string `json:"workspaces"`
				}{host.Name, machineNameOf(cfg, host), remoteURL(host, s), s, onOrNone(reach)})
			}
			state := "not answering"
			if s.Running {
				state = "running"
			}
			cmd.Printf("remote      %s on %s\n", host.Name, machineNameOf(cfg, host))
			cmd.Printf("state       %s%s\n", state, versionNote(s.Version))
			cmd.Printf("address     %s\n", orDash(remoteURL(host, s)))
			cmd.Printf("workspaces  %s\n", orDash(strings.Join(reach, ", ")))
			cmd.Printf("clients     %s\n", orDash(strings.Join(s.Clients, ", ")))
			if !s.Configured {
				cmd.Println("It has no configuration yet: `devmachine remote allow <workspace>` gives it one.")
			}
			if s.Problem != "" {
				cmd.Printf("problem     %s\n", s.Problem)
			}
			return nil
		},
	}
}

func versionNote(v string) string {
	if v == "" {
		return ""
	}
	return ", CLI " + v
}

// remoteURL is where a client calls. The scheme is the one the package was
// told to publish with; with none, the Remote stays on its own loopback.
func remoteURL(host config.Workspace, s remoteStatus) string {
	if s.Port == 0 {
		return ""
	}
	publish, _ := host.Settings[remotePackage+".publish"].(string)
	if publish == "" {
		publish = "https"
	}
	if publish == "none" || s.Tailnet.Name == "" {
		return fmt.Sprintf("http://127.0.0.1:%d", s.Port)
	}
	return fmt.Sprintf("%s://%s:%d", publish, s.Tailnet.Name, s.Port)
}

func newRemotePairCmd(opts *options, remoteName *string) *cobra.Command {
	var asQR bool
	cmd := &cobra.Command{
		Use:   "pair <client>",
		Short: "Make a token for a new client and show it, once, with the address to call",
		Long: "Each client has a token of its own. The Remote keeps only a hash of it, so this is " +
			"the only time the token is shown: put it in the client now. A name already in use is " +
			"refused; `remote revoke` it first.\n\n" +
			"With --qr the address and the token are also drawn as a code a phone can scan. The " +
			"code holds the token, so show it only where nobody else can see or record your screen.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			host, err := remoteHost(cfg, *remoteName)
			if err != nil {
				return err
			}
			s, err := readRemoteStatus(cmd.Context(), opts, host)
			if err != nil {
				return err
			}
			out, err := askRemote(cmd.Context(), opts, host, "pair", args[0])
			if err != nil {
				return err
			}
			var made struct {
				Name  string `json:"name"`
				Token string `json:"token"`
			}
			if err := json.Unmarshal([]byte(out), &made); err != nil || made.Token == "" {
				return fmt.Errorf("%s did not give a token back", host.Name)
			}
			url := remoteURL(host, s)
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]string{"client": made.Name, "url": url, "token": made.Token})
			}
			cmd.Printf("address  %s\n", orDash(url))
			cmd.Printf("token    %s\n", made.Token)
			if asQR {
				cmd.Println()
				if err := writeQR(cmd.OutOrStdout(), pairingCode(url, made.Token)); err != nil {
					return fmt.Errorf("the code could not be drawn: %w", err)
				}
			}
			cmd.PrintErrf("This is the only time the token for %s is shown.\n", made.Name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&asQR, "qr", false, "also draw the address and the token as a code a phone can scan")
	return cmd
}

func newRemoteRevokeCmd(opts *options, remoteName *string) *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <client>",
		Short: "Take a client's token away, at once",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			host, err := remoteHost(cfg, *remoteName)
			if err != nil {
				return err
			}
			if _, err := askRemote(cmd.Context(), opts, host, "revoke", args[0]); err != nil {
				return err
			}
			if opts.format != formatJSON {
				cmd.Printf("%s can no longer call %s.\n", args[0], host.Name)
			}
			return nil
		},
	}
}

func newRemotePushCmd(opts *options, remoteName *string) *cobra.Command {
	return &cobra.Command{
		Use:   "push",
		Short: "Send the Remote the workspaces that let it in, and how to reach them",
		Long: "The Remote keeps a copy of your configuration cut down to what it may use: the " +
			"workspaces that let it in, the machines they are on, and the host key you trusted for " +
			"each. `remote allow` and `remote deny` send it for you; run this after a change they do " +
			"not know about, such as a machine's new address.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			host, err := remoteHost(cfg, *remoteName)
			if err != nil {
				return err
			}
			return pushRemoteConfig(cmd, opts, host)
		},
	}
}

func newRemoteAllowCmd(opts *options, remoteName *string) *cobra.Command {
	var from string
	c := &cobra.Command{
		Use:   "allow <workspace>...",
		Short: "Let the Remote reach these workspaces",
		Long: "It adds the " + remoteGatePackage + " package to each workspace, with the Remote's " +
			"public key and the only address that key is accepted from, and sends the Remote its new " +
			"list. Nothing on a machine changes until you sync it: the sync is what installs the gate " +
			"and the key.\n\n" +
			"--from is the address the workspaces see the Remote come from. Left out, it is the " +
			"Remote's own addresses in your tailnet.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			host, err := remoteHost(cfg, *remoteName)
			if err != nil {
				return err
			}
			for _, name := range args {
				if _, err := cfg.Workspace(name); err != nil {
					return err
				}
				if name == host.Name {
					return fmt.Errorf("%s is the Remote itself", name)
				}
			}
			s, err := readRemoteStatus(cmd.Context(), opts, host)
			if err != nil {
				return err
			}
			if s.PublicKey == "" {
				return fmt.Errorf("%s has no key yet: sync %s first", host.Name, machineNameOf(cfg, host))
			}
			if from == "" {
				from = strings.Join(s.Tailnet.Addresses, ",")
			}
			if from == "" {
				return fmt.Errorf("%s is in no tailnet, so the address it comes from is not known: say it with --from", host.Name)
			}
			entry := gateRemote{Name: host.Name, Key: s.PublicKey, From: from}
			for _, name := range args {
				if err := setGateRemotes(cmd, opts, name, func(list []gateRemote) []gateRemote {
					list = slices.DeleteFunc(list, func(r gateRemote) bool { return r.Name == host.Name })
					return append(list, entry)
				}); err != nil {
					return err
				}
			}
			if err := pushRemoteConfig(cmd, opts, host); err != nil {
				return err
			}
			return syncHint(cmd, opts, args)
		},
	}
	c.Flags().StringVar(&from, "from", "", "the address the workspaces see the Remote come from")
	return c
}

func newRemoteDenyCmd(opts *options, remoteName *string) *cobra.Command {
	return &cobra.Command{
		Use:   "deny <workspace>...",
		Short: "Stop the Remote from reaching these workspaces",
		Long: "It takes the Remote out of each workspace's list and tells the Remote, which stops " +
			"asking at once. The key itself leaves the workspace on the next sync of its machine.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			host, err := remoteHost(cfg, *remoteName)
			if err != nil {
				return err
			}
			for _, name := range args {
				w, err := cfg.Workspace(name)
				if err != nil {
					return err
				}
				if !letsIn(w, host.Name) {
					return fmt.Errorf("%s does not let %s in", name, host.Name)
				}
			}
			for _, name := range args {
				if err := setGateRemotes(cmd, opts, name, func(list []gateRemote) []gateRemote {
					return slices.DeleteFunc(list, func(r gateRemote) bool { return r.Name == host.Name })
				}); err != nil {
					return err
				}
			}
			if err := pushRemoteConfig(cmd, opts, host); err != nil {
				return err
			}
			return syncHint(cmd, opts, args)
		},
	}
}

// setGateRemotes rewrites one workspace's list of Remotes through the same
// door `workspaces edit` uses, so the setting is checked against the
// package's own declaration before it is written.
func setGateRemotes(cmd *cobra.Command, opts *options, name string, change func([]gateRemote) []gateRemote) error {
	cfg, err := loadConfig(opts)
	if err != nil {
		return err
	}
	w, err := cfg.Workspace(name)
	if err != nil {
		return err
	}
	list := change(gateRemotes(w))
	if list == nil {
		list = []gateRemote{}
	}
	value, err := json.Marshal(list)
	if err != nil {
		return fmt.Errorf("writing the list of Remotes: %w", err)
	}
	edit := workspaceEditOptions{set: []string{remoteGateSetting + "=" + string(value)}, yes: true}
	if !slices.Contains(w.Packages, remoteGatePackage) {
		edit.add = []string{remoteGatePackage}
	}
	return runWorkspaceEdit(cmd, opts, name, edit)
}

// syncHint names the sync that carries the change to each workspace, and no
// wider: the rest of the machine has nothing new to apply.
func syncHint(cmd *cobra.Command, opts *options, workspaces []string) error {
	if opts.format == formatJSON {
		return nil
	}
	for _, name := range workspaces {
		cmd.Printf("Next: `devmachine sync --workspace %s`.\n", name)
	}
	return nil
}
