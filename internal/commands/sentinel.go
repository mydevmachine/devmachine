package commands

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/gitwatch"
	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/mydevmachine/devmachine/internal/sentinel"
	"github.com/mydevmachine/devmachine/internal/stats"
	"github.com/mydevmachine/devmachine/internal/trust"
	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
)

const (
	// sentinelBinary is a copy of the CLI for the sentinel and the hub,
	// apart from any devmachine a package manager put on the machine.
	sentinelBinary     = "/usr/local/libexec/devmachine/devmachine"
	sentinelStateLinux = "/var/lib/devmachine-sentinel"
	sentinelStateMac   = "/Library/Application Support/devmachine-sentinel"
	sentinelUnit       = "/etc/systemd/system/devmachine-sentinel.service"
	sentinelPlist      = "/Library/LaunchDaemons/sh.mydevmachine.sentinel.plist"
	sentinelLabel      = "sh.mydevmachine.sentinel"
)

func newSentinelCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "sentinel",
		Short: "The program on a machine that answers the hub for it",
		Long: "A sentinel runs on a machine as a service. It dials the hub and keeps that one " +
			"connection open; the hub sends its requests down it, so the machine opens no port and " +
			"nobody logs in to it to ask how it is. A machine without one is still reached over SSH.\n\n" +
			"`deploy` runs on your computer and sets one up on a machine over SSH. `run`, `install` " +
			"and `uninstall` run on the machine itself.",
	}
	c.AddCommand(newSentinelRunCmd(), newSentinelInstallCmd(), newSentinelUninstallCmd(), newSentinelDeployCmd(opts))
	return c
}

func newSentinelRunCmd() *cobra.Command {
	var hubURLs, hubKeys []string
	var check sentinelVerify
	var machine, workspace string
	c := &cobra.Command{
		Use:   "run",
		Short: "Connect to the hub and answer it until stopped",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := device.Dir()
			if err != nil {
				return err
			}
			signer, err := device.Key(dir)
			if err != nil {
				return err
			}
			hubs, err := pairHubs(hubURLs, hubKeys)
			if err != nil {
				return err
			}
			state, err := device.Load(dir)
			if err != nil {
				return err
			}
			if state.Name == "" {
				return errors.New("the sentinel has no machine name: `devmachine device name <machine>` sets it, as `sentinel deploy` does")
			}
			if machine == "" {
				machine = state.Name
			}
			current, err := user.Current()
			if err != nil {
				return fmt.Errorf("finding the account the sentinel runs as: %w", err)
			}
			local := remote.Local()
			ops := sentinel.Ops{Local: local, Current: current.Username, Lock: sentinel.NewLock(dir)}
			if os.Geteuid() != 0 || workspace != "" {
				ops.Only = current.Username
			}
			if workspace != "" {
				if os.Geteuid() == 0 {
					return errors.New("a workspace's sentinel runs as the workspace's account, never as root")
				}
				ops.Workspace = workspace
			}
			ctx, stop := stopSignals(cmd.Context())
			defer stop()
			var verified func() bool
			if check.on() {
				v, store, err := check.verifier(dir)
				if err != nil {
					return err
				}
				ops.Verify, verified = v, verifies(store)
				go syncRegistry(ctx, store, hubs, signer, cmd.ErrOrStderr())
				if check.Until == "" {
					cmd.PrintErrf("Typed changes run only with the signature of a device in the trust registry %s, "+
						"but the hub's own commands still run, as any account: deploy with --hub-commands-until to stop them.\n", check.Anchor)
				} else {
					cmd.PrintErrf("Changes run only with the signature of a device in the trust registry %s; %s.\n",
						check.Anchor, cutOverNote(check.Until, now()))
				}
			}
			watch := &sentinel.Watch{Git: true}
			go watchMachine(ctx, stats.NewLive(runtime.GOOS), watch, time.Second)
			go watchRepositories(ctx, gitwatch.New(runtime.GOOS), watch, time.Second)
			// One connection per hub, all answering through the same ops and
			// lock: a request from either hub waits for the other's to finish.
			errs := make(chan error, len(hubs))
			for _, h := range hubs {
				pinned, _ := parseHubKey(h.Key)
				cmd.PrintErrf("Sentinel for %s, answering as %s.\n", h.URL, current.Username)
				go func() {
					errs <- sentinel.Run(ctx, sentinel.Options{
						Hub: h.URL, Signer: signer, HubKey: pinned, Machine: machine,
						Version: version, Handle: ops.Handle, Log: cmd.ErrOrStderr(), Verifies: verified, Watch: watch,
						Stats: func(ctx context.Context) (any, error) { return stats.Collect(ctx, local) },
					})
				}()
			}
			var all []error
			for range hubs {
				if err := <-errs; err != nil && !errors.Is(err, context.Canceled) {
					all = append(all, err)
				}
			}
			return errors.Join(all...)
		},
	}
	c.Flags().StringArrayVar(&hubURLs, "hub", nil, "a hub's URL, such as http://100.64.0.1:7433; repeat for each hub")
	c.Flags().StringArrayVar(&hubKeys, "hub-key", nil, "that hub's public key, in the same order: only requests it signed are run")
	c.Flags().StringVar(&machine, "machine", "", "the machine this sentinel answers for, when its own name is a workspace's sentinel (default: its name)")
	c.Flags().StringVar(&workspace, "workspace", "", "the one workspace this sentinel answers for, running as its account")
	_ = c.Flags().MarkHidden("machine")
	_ = c.Flags().MarkHidden("workspace")
	verifyFlags(c, &check)
	return c
}

// verifyFlags are the flags that turn on the check of the asking device. They
// stay hidden until the trust registry is released.
func verifyFlags(c *cobra.Command, check *sentinelVerify) {
	c.Flags().StringVar(&check.Anchor, "trust-anchor", "", "run a change only when a device in the trust registry with this anchor signed it")
	c.Flags().StringArrayVar(&check.Accounts, "account", nil, "a workspace on this machine and its account, as workspace=account; repeat for each")
	c.Flags().StringVar(&check.Until, "hub-commands-until", "", "when the hub's own commands stop being run, such as 2027-02-01T00:00:00Z (default: never)")
	c.Flags().StringVar(&check.Head, "trust-head", "", "the registry entry the sentinel's copy must hold, as the number of entries up to it, a colon, and its hash")
	for _, f := range []string{"trust-anchor", "account", "hub-commands-until", "trust-head"} {
		_ = c.Flags().MarkHidden(f)
	}
}

func newSentinelInstallCmd() *cobra.Command {
	var hubURLs, hubKeys []string
	var check sentinelVerify
	c := &cobra.Command{
		Use:   "install",
		Short: "Run the sentinel as a system service on this machine (as root)",
		Long: "On Linux it writes a systemd unit, on macOS a LaunchDaemon, both running `" + sentinelBinary +
			" sentinel run`. The sentinel keeps its key and lock in " + sentinelStateLinux + " (Linux) or " +
			sentinelStateMac + " (macOS).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			hubs, err := pairHubs(hubURLs, hubKeys)
			if err != nil {
				return err
			}
			if check.on() {
				if _, err := check.parse(); err != nil {
					return err
				}
			}
			script, err := installScript(runtime.GOOS, hubs, check.args())
			if err != nil {
				return err
			}
			if _, err := remote.Local().Run(cmd.Context(), script); err != nil {
				return fmt.Errorf("installing the sentinel service: %w", err)
			}
			cmd.Println("The sentinel is running as a service.")
			return nil
		},
	}
	c.Flags().StringArrayVar(&hubURLs, "hub", nil, "a hub's URL; repeat for each hub")
	c.Flags().StringArrayVar(&hubKeys, "hub-key", nil, "that hub's public key, in the same order")
	verifyFlags(c, &check)
	return c
}

func newSentinelUninstallCmd() *cobra.Command {
	var workspace string
	c := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop the sentinel service and remove it, its key and its lock (as root)",
		Long: "It leaves " + sentinelBinary + " in place: the CLI may be there for other reasons. " +
			"Take the sentinel out of the network's trust with `devmachine auth rm <machine>`.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			script := uninstallScript(runtime.GOOS)
			if workspace != "" {
				if !sentinelWorkspace.MatchString(workspace) {
					return fmt.Errorf("%q is not a workspace name", workspace)
				}
				script = uninstallWorkspaceScript(runtime.GOOS, workspace)
			}
			if _, err := remote.Local().Run(cmd.Context(), script); err != nil {
				return fmt.Errorf("removing the sentinel service: %w", err)
			}
			if workspace != "" {
				cmd.Printf("The sentinel of %s is gone from this machine; its key stays in the account's ~/.devmachine-sentinel.\n", workspace)
				return nil
			}
			cmd.Println("The sentinel is gone from this machine.")
			return nil
		},
	}
	c.Flags().StringVar(&workspace, "workspace", "", "remove the sentinel of this workspace instead of the machine's")
	return c
}

// sentinelWorkspace is the shape of a workspace name that goes into a
// service's name and a sentinel's.
var sentinelWorkspace = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// uninstallWorkspaceScript stops and removes a workspace sentinel's service.
// Its key stays in the account's home, which this does not touch.
func uninstallWorkspaceScript(goos, workspace string) string {
	svc := workspaceService(workspace, "", "/")
	if goos == "darwin" {
		return "launchctl bootout system/" + svc.label + " 2>/dev/null || true\nrm -f " + sentinelQuote(svc.plist) + "\n"
	}
	return "systemctl disable --now " + svc.unitName + " >/dev/null 2>&1 || true\nrm -f " + svc.unit +
		"\nsystemctl daemon-reload\n"
}

// safeURL is the shape a hub URL may take: it goes into a systemd unit and a
// plist, so nothing in it may end a line, split an argument or start markup.
var safeURL = regexp.MustCompile(`^https?://[A-Za-z0-9.\-]+(:[0-9]{1,5})?(/[A-Za-z0-9._~/\-]*)?$`)

func checkHubURL(hubURL string) error {
	if !safeURL.MatchString(hubURL) {
		return fmt.Errorf("%q is not a hub URL this can install: give http(s)://host:port, with no spaces, quotes or query", hubURL)
	}
	if _, err := url.Parse(hubURL); err != nil {
		return fmt.Errorf("%q is not a URL: %w", hubURL, err)
	}
	return nil
}

// checkPlainHTTP refuses a hub reached over plain http at a public address,
// when a service or hub.yml is about to be set up for it. A sentinel already
// running for one keeps running.
func checkPlainHTTP(hubURL string) error {
	u, err := url.Parse(hubURL)
	if err != nil {
		return fmt.Errorf("%q is not a URL: %w", hubURL, err)
	}
	if u.Scheme != "http" {
		return nil
	}
	host := u.Hostname()
	if numericHost.MatchString(host) {
		addr, err := netip.ParseAddr(host)
		if err != nil {
			return fmt.Errorf("%s writes its address in a form only some systems read: write it as four numbers, such as 100.64.0.1", hubURL)
		}
		host = addr.String()
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return nil
	}
	if !privateAddress(net.IP(addr.WithZone("").Unmap().AsSlice())) {
		return fmt.Errorf("%s is a public address over plain http: anyone on the way could read and change what the "+
			"hub sends this machine. Use the hub's tailnet address, or https", hubURL)
	}
	return nil
}

// numericHost is a host made only of numbers, in any base a resolver might
// read as an address, such as 3405803783 or 0xcb.0.0x71.7.
var numericHost = regexp.MustCompile(`(?i)^(0x[0-9a-f]+|[0-9]+)(\.(0x[0-9a-f]+|[0-9]+)){0,3}$`)

// tailnetRange is the shared address space Tailscale gives its machines.
var tailnetRange = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// privateAddress is an address no stranger on the internet sits in front of:
// this machine, a private network, or the tailnet.
func privateAddress(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || tailnetRange.Contains(ip)
}

// parseHubKey reads the hub's key and gives it back in one canonical line,
// which is all an install script ever writes.
func parseHubKey(line string) (ssh.PublicKey, error) {
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return nil, fmt.Errorf("the hub key is not an SSH public key: %w", err)
	}
	return pub, nil
}

// hubTarget is a hub a sentinel connects to: where, and the key it pins.
type hubTarget struct {
	URL string
	Key string
}

// pairHubs matches each --hub with its --hub-key, checks both and returns
// them with the key in one canonical line.
func pairHubs(urls, keys []string) ([]hubTarget, error) {
	if len(urls) == 0 {
		return nil, errors.New("give at least one --hub, with its --hub-key")
	}
	if len(urls) != len(keys) {
		return nil, fmt.Errorf("%d --hub and %d --hub-key: give one key for each hub, in the same order", len(urls), len(keys))
	}
	hubs := make([]hubTarget, 0, len(urls))
	for i := range urls {
		if err := checkHubURL(urls[i]); err != nil {
			return nil, err
		}
		pub, err := parseHubKey(keys[i])
		if err != nil {
			return nil, err
		}
		hubs = append(hubs, hubTarget{URL: urls[i], Key: pub.Type() + " " + base64.StdEncoding.EncodeToString(pub.Marshal())})
	}
	return hubs, nil
}

// serviceArg is what an extra argument may hold to go into a unit or a plist
// as one word, whatever checked it before.
var serviceArg = regexp.MustCompile(`^[A-Za-z0-9._=:/+-]+$`)

// sentinelService is where one sentinel's service lives: the machine's own,
// run as root, or a workspace's, run as that workspace's account.
type sentinelService struct {
	unit, unitName, plist, label, state string
	// account is who the service runs as; empty is root.
	account string
}

func rootService(goos string) sentinelService {
	state := sentinelStateLinux
	if goos == "darwin" {
		state = sentinelStateMac
	}
	return sentinelService{unit: sentinelUnit, unitName: "devmachine-sentinel", plist: sentinelPlist, label: sentinelLabel, state: state}
}

// workspaceService is the service of a workspace's own sentinel, keeping its
// key in the account's home.
func workspaceService(workspace, account, home string) sentinelService {
	return sentinelService{
		unit:     "/etc/systemd/system/devmachine-sentinel-" + workspace + ".service",
		unitName: "devmachine-sentinel-" + workspace,
		plist:    "/Library/LaunchDaemons/" + sentinelLabel + "." + workspace + ".plist",
		label:    sentinelLabel + "." + workspace,
		state:    strings.TrimRight(home, "/") + "/.devmachine-sentinel",
		account:  account,
	}
}

func installScript(goos string, targets []hubTarget, extra []string) (string, error) {
	return installScriptFor(goos, rootService(goos), targets, extra)
}

func installScriptFor(goos string, svc sentinelService, targets []hubTarget, extra []string) (string, error) {
	if svc.account != "" && !sentinelWorkspace.MatchString(strings.TrimPrefix(svc.label, sentinelLabel+".")) {
		return "", fmt.Errorf("%q cannot name a service", svc.label)
	}
	urls := make([]string, len(targets))
	keys := make([]string, len(targets))
	for i, t := range targets {
		urls[i], keys[i] = t.URL, t.Key
	}
	for _, u := range urls {
		if err := checkPlainHTTP(u); err != nil {
			return "", err
		}
	}
	hubs, err := pairHubs(urls, keys)
	if err != nil {
		return "", err
	}
	q := sentinelQuote
	unitArgs := ""
	plistArgs := ""
	x := func(v string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(v))
		return b.String()
	}
	for _, h := range hubs {
		unitArgs += " --hub " + h.URL + " --hub-key \"" + h.Key + "\""
		plistArgs += `<string>--hub</string><string>` + x(h.URL) + `</string><string>--hub-key</string><string>` + x(h.Key) + `</string>`
	}
	for _, a := range extra {
		if !serviceArg.MatchString(a) {
			return "", fmt.Errorf("%q cannot go in the service's command line", a)
		}
		unitArgs += " " + a
		plistArgs += `<string>` + x(a) + `</string>`
	}
	if svc.account != "" && config.ValidAccountName(svc.account) != nil {
		return "", fmt.Errorf("%q is not an account a sentinel can run as", svc.account)
	}
	if strings.ContainsAny(svc.state, "\n\"'\\%$`") || (goos == "linux" && strings.ContainsAny(svc.state, " \t")) {
		return "", fmt.Errorf("%q cannot hold a sentinel's key", svc.state)
	}
	// A workspace's state is made by its account, never by root: the account
	// owns its home and could leave a link there for root to follow.
	as := ""
	if svc.account != "" {
		as = "sudo -n -H -u " + q(svc.account) + " "
	}
	prepare := "set -e\n" + as + "mkdir -p " + q(svc.state) + "\n" + as + "chmod 700 " + q(svc.state)
	switch goos {
	case "linux":
		user := ""
		if svc.account != "" {
			user = "User=" + svc.account + "\n"
		}
		unit := "[Unit]\nDescription=Devmachine sentinel\nAfter=network-online.target\nWants=network-online.target\n\n" +
			"[Service]\n" + user + "Environment=" + device.EnvVar + "=" + svc.state + "\n" +
			"ExecStart=" + sentinelBinary + " sentinel run" + unitArgs + "\n" +
			"Restart=always\nRestartSec=5\n\n[Install]\nWantedBy=multi-user.target\n"
		return prepare + "\nprintf '%s' " + q(unit) + " > " + svc.unit +
			"\nsystemctl daemon-reload\nsystemctl enable " + svc.unitName + " >/dev/null 2>&1\nsystemctl restart " + svc.unitName + "\n", nil
	case "darwin":
		plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + svc.label + `</string>` + userName(svc.account, x) + `
<key>ProgramArguments</key><array><string>` + sentinelBinary + `</string><string>sentinel</string><string>run</string>` + plistArgs + `</array>
<key>EnvironmentVariables</key><dict><key>` + device.EnvVar + `</key><string>` + x(svc.state) + `</string></dict>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
</dict></plist>
`
		return prepare + "\nprintf '%s' " + q(plist) + " > " + q(svc.plist) +
			"\n" + relaunchDaemon(svc.label, svc.plist), nil
	}
	return "", fmt.Errorf("a sentinel runs on Linux or macOS, not %s", goos)
}

// relaunchDaemon unloads a LaunchDaemon and loads it again. bootout returns
// before launchd has let the old job go, and a bootstrap at that moment fails
// with "5: Input/output error", so it waits for the job to be gone first.
func relaunchDaemon(label, plist string) string {
	return "launchctl bootout system/" + label + " 2>/dev/null || true\n" +
		"i=0; while launchctl print system/" + label + " >/dev/null 2>&1 && [ $i -lt 50 ]; do sleep 0.2; i=$((i+1)); done\n" +
		"launchctl bootstrap system " + plist + "\n"
}

func uninstallScript(goos string) string {
	if goos == "darwin" {
		return "launchctl bootout system/" + sentinelLabel + " 2>/dev/null || true\nrm -f " + sentinelPlist +
			"\nrm -rf " + sentinelQuote(sentinelStateMac) + "\n"
	}
	return "systemctl disable --now devmachine-sentinel >/dev/null 2>&1 || true\nrm -f " + sentinelUnit +
		"\nsystemctl daemon-reload\nrm -rf " + sentinelStateLinux + "\n"
}

func sentinelQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func newSentinelDeployCmd(opts *options) *cobra.Command {
	var (
		hubURLs   []string
		hubKeys   []string
		binary    string
		until     string
		workspace string
		every     bool
		retire    bool
	)
	c := &cobra.Command{
		Use:   "deploy <machine>",
		Short: "Set up a sentinel on a machine over SSH and trust its key",
		Long: "It copies the CLI to " + sentinelBinary + " on the machine, makes the sentinel's key " +
			"there, trusts that key in " + auth.FileName + " as the machine's sentinel, and installs the " +
			"service pointed at the hubs. Without --hub, those are every hub in " + hubFileName + ", at the " +
			"address and with the key recorded there. --binary is the CLI built for the machine's system; without it, " +
			"the release of this CLI's own version is downloaded on the machine.\n\n" +
			"The private key never leaves the machine. Run it again after a hub joins or leaves.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(opts)
			if err != nil {
				return err
			}
			m, err := cfg.Machine(args[0])
			if err != nil {
				return err
			}
			if err := requireAdministrator(m, "run a sentinel there, which is a system service"); err != nil {
				return err
			}
			if m.Self {
				return errors.New("this computer is that machine: run `devmachine sentinel install` here instead")
			}
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			if len(hubURLs) == 0 && len(hubKeys) == 0 {
				f, err := readHubs(dir)
				if err != nil {
					return err
				}
				for _, h := range f.Hubs {
					hubURLs = append(hubURLs, h.Address)
					hubKeys = append(hubKeys, h.Key)
				}
				if len(hubURLs) == 0 {
					return errors.New("no hub in " + hubFileName + ": run `hub deploy` or `hub join` first, or give --hub and --hub-key")
				}
			}
			hubs, err := pairHubs(hubURLs, hubKeys)
			if err != nil {
				return err
			}
			for _, h := range hubs {
				if err := checkPlainHTTP(h.URL); err != nil {
					return err
				}
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
			defer cancel()
			raw, _, err := dial(ctx, m, "")
			if err != nil {
				return err
			}
			defer raw.Close()
			if retire && !every {
				return errors.New("--retire-root goes with --every-workspace: the machine's sentinel is retired once every workspace has its own")
			}
			if every && workspace != "" {
				return errors.New("give --workspace or --every-workspace, not both")
			}
			var targets []*config.Workspace
			switch {
			case every:
				for _, w := range cfg.WorkspacesOn(m.Name) {
					targets = append(targets, &w)
				}
				if len(targets) == 0 {
					return fmt.Errorf("%s has no workspace to give a sentinel", m.Name)
				}
			case workspace != "":
				w, err := cfg.Workspace(workspace)
				if err != nil {
					return err
				}
				if w.Machine != m.Name {
					return fmt.Errorf("the workspace %s is on %s, not %s", w.Name, w.Machine, m.Name)
				}
				targets = []*config.Workspace{&w}
			default:
				targets = []*config.Workspace{nil}
			}
			for _, w := range targets {
				if w == nil {
					continue
				}
				if err := canHaveSentinel(cfg, m.Name, *w); err != nil {
					return err
				}
			}
			check, err := deployCheck(cfg, m.Name, until)
			if err != nil {
				return err
			}
			if check.on() && check.Until == "" {
				cmd.PrintErrln("Warning: the sentinel checks the asking device only for typed changes. Until a " +
					"--hub-commands-until date passes, the hub's own commands still run on it, as any account, root " +
					"included, so a hub that turns on you can still run anything.")
			}
			names := make([]string, len(hubs))
			for i, h := range hubs {
				names[i] = h.URL
			}
			client := elevate(raw)
			if err := installSentinelBinary(ctx, raw, client, binary); err != nil {
				return err
			}
			for _, w := range targets {
				id, extra := sentinelIdentity{Name: m.Name}, check.args()
				if w != nil {
					id = workspaceSentinel(m.Name, w.Name)
					one := check
					if one.on() {
						one.Accounts = accountsOn(map[string]string{w.Name: w.LinuxUser()})
					}
					extra = append(one.args(), "--machine", m.Name, "--workspace", w.Name)
				}
				key, err := deploySentinelService(ctx, client, id.Name, w, hubs, extra)
				if err != nil {
					return err
				}
				if err := trustSentinelAs(cmd, dir, id, key); err != nil {
					return err
				}
				if w == nil {
					cmd.Printf("The sentinel on %s answers %s.\n", m.Name, strings.Join(names, " and "))
					continue
				}
				cmd.Printf("The sentinel of %s on %s runs as %s and answers %s.\n", w.Name, m.Name, w.LinuxUser(), strings.Join(names, " and "))
			}
			if !retire {
				return nil
			}
			return retireRootSentinel(cmd, client, dir, m.Name, targets, hubURLs)
		},
	}
	c.Flags().StringArrayVar(&hubURLs, "hub", nil, "a hub's URL as the machine reaches it; repeat for each (default: the hubs in "+hubFileName+")")
	c.Flags().StringArrayVar(&hubKeys, "hub-key", nil, "that hub's public key, in the same order")
	c.Flags().StringVar(&binary, "binary", "", "the devmachine binary built for the machine")
	c.Flags().StringVar(&until, "hub-commands-until", "", "when the sentinel stops running the hub's own commands, such as 2027-02-01T00:00:00Z (default: never)")
	_ = c.Flags().MarkHidden("hub-commands-until")
	c.Flags().StringVar(&workspace, "workspace", "", "deploy the sentinel of this workspace instead, running as its account and not as root")
	c.Flags().BoolVar(&every, "every-workspace", false, "deploy a sentinel for each workspace on the machine")
	c.Flags().BoolVar(&retire, "retire-root", false, "with --every-workspace: then check each runs, and remove the machine's root sentinel and its trust")
	return c
}

// canHaveSentinel says whether a workspace of the machine can have a
// sentinel of its own.
func canHaveSentinel(cfg config.Config, machine string, w config.Workspace) error {
	if w.LinuxUser() == "root" {
		return fmt.Errorf("the workspace %s runs as root: its sentinel would be the machine's", w.Name)
	}
	if !sentinelWorkspace.MatchString(w.Name) {
		return fmt.Errorf("%q cannot name a service: a workspace with a sentinel of its own takes letters, numbers, dots, underscores and hyphens", w.Name)
	}
	id := workspaceSentinel(machine, w.Name)
	if _, err := cfg.Machine(id.Name); err == nil {
		return fmt.Errorf("a machine is named %s, the name the sentinel of %s would take: rename one of them first", id.Name, w.Name)
	}
	return nil
}

// retireRootSentinel removes the machine's root sentinel once each of its
// workspaces' sentinels is running: replace, verify, then retire.
func retireRootSentinel(cmd *cobra.Command, client remote.Client, dir, machine string, workspaces []*config.Workspace, hubURLs []string) error {
	ctx := cmd.Context()
	kernel, err := client.Run(ctx, remote.UnameCommand)
	if err != nil {
		return fmt.Errorf("reading which system the machine runs: %w", err)
	}
	goos := "linux"
	if strings.TrimSpace(kernel) == remote.KernelDarwin {
		goos = "darwin"
	}
	for _, w := range workspaces {
		svc := workspaceService(w.Name, "", "/")
		probe := "systemctl is-active --quiet " + svc.unitName
		if goos == "darwin" {
			probe = "launchctl print system/" + svc.label + " | grep -q 'state = running'"
		}
		running := false
		for range 10 {
			if _, err := client.Run(ctx, probe); err == nil {
				running = true
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
		if !running {
			return fmt.Errorf("the sentinel of %s is not running, so the machine's sentinel stays", w.Name)
		}
	}
	want := make([]string, len(workspaces))
	for i, w := range workspaces {
		want[i] = workspaceSentinel(machine, w.Name).Name
	}
	if err := waitForSentinels(ctx, machine, want, hubURLs); err != nil {
		return fmt.Errorf("%w, so the machine's sentinel stays", err)
	}
	if _, err := client.Run(ctx, uninstallScript(goos)); err != nil {
		return fmt.Errorf("removing the machine's sentinel: %w", err)
	}
	if err := untrustSentinel(cmd, dir, machine); err != nil {
		return fmt.Errorf("the machine's sentinel is uninstalled, but its key is still trusted: run `devmachine auth rm %s`: %w", machine, err)
	}
	cmd.Printf("The machine's sentinel on %s is retired: no root service answers the hubs there.\n", machine)
	return nil
}

// sentinelsWait is how long retiring a machine's sentinel waits for every
// hub to see the workspaces' sentinels: a hub learns a new key from the
// configuration's remote, every minute, and a sentinel refused meanwhile
// waits longer between attempts.
var sentinelsWait = 4 * time.Minute

// waitForSentinels waits until each hub lists every sentinel in want as
// connected for the machine.
func waitForSentinels(ctx context.Context, machine string, want, hubURLs []string) error {
	ctx, cancel := context.WithTimeout(ctx, sentinelsWait)
	defer cancel()
	for _, hubURL := range hubURLs {
		for {
			missing, err := sentinelsMissing(ctx, hubURL, machine, want)
			if err == nil && len(missing) == 0 {
				break
			}
			select {
			case <-ctx.Done():
				if err != nil {
					return fmt.Errorf("the hub %s could not be asked whether the sentinels are connected: %w", hubURL, err)
				}
				return fmt.Errorf("the hub %s does not see %s connected", hubURL, strings.Join(missing, ", "))
			case <-time.After(3 * time.Second):
			}
		}
	}
	return nil
}

// sentinelsMissing is the sentinels in want the hub does not list as
// connected for the machine.
func sentinelsMissing(ctx context.Context, hubURL, machine string, want []string) ([]string, error) {
	resp, err := signedGetAt(ctx, hubURL, "/v1/machines")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the hub answered %s", resp.Status)
	}
	var body struct {
		Machines []struct {
			Name      string   `json:"name"`
			Sentinels []string `json:"sentinels"`
		} `json:"machines"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("reading the machines: %w", err)
	}
	var have []string
	for _, m := range body.Machines {
		if m.Name == machine {
			have = m.Sentinels
		}
	}
	var missing []string
	for _, name := range want {
		if !slices.Contains(have, name) {
			missing = append(missing, name)
		}
	}
	return missing, nil
}

// untrustSentinel takes a sentinel out of trust, in the registry when this
// device pinned one, else in auth.yml. One that is not trusted is left as it is.
func untrustSentinel(cmd *cobra.Command, dir, name string) error {
	r, err := openRegistryIn(dir, cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	if r != nil {
		r.refresh(cmd.Context())
		st, err := r.store.State()
		if err != nil {
			return err
		}
		if _, ok := st.Named(name); !ok {
			return nil
		}
		return r.write(cmd.Context(), trust.OpRemove, &trust.Device{Name: name})
	}
	f, err := auth.Read(dir)
	if err != nil {
		return err
	}
	if !f.Remove(name) {
		return nil
	}
	if err := auth.Write(dir, f); err != nil {
		return err
	}
	repo.AutoCommit(cmd.Context(), dir, "chore(config): stop trusting sentinel "+name)
	return nil
}

// workspaceSentinel is the name a workspace's sentinel is trusted under:
// its machine's name, a dot and the workspace's. Deploy refuses it when a
// machine has that name, since a CLI that drops the sentinel's machine would
// let it stand for that machine.
func workspaceSentinel(machine, workspace string) sentinelIdentity {
	return sentinelIdentity{Name: machine + "." + workspace, Machine: machine, Workspace: workspace}
}

// deployCheck is the check of the asking device a sentinel gets from this
// device: on once this device pinned a trust registry, with the machine's
// workspaces as they are now.
func deployCheck(cfg config.Config, machine, until string) (sentinelVerify, error) {
	stateDir, err := device.Dir()
	if err != nil {
		return sentinelVerify{}, err
	}
	anchor, err := readAnchor(stateDir)
	if err != nil {
		return sentinelVerify{}, err
	}
	if anchor == "" {
		if until != "" {
			return sentinelVerify{}, errors.New("--hub-commands-until needs a trust registry: this device pinned none")
		}
		return sentinelVerify{}, nil
	}
	accounts := map[string]string{}
	for _, w := range cfg.WorkspacesOn(machine) {
		accounts[w.Name] = w.LinuxUser()
	}
	head, err := registryHead(stateDir, anchor)
	if err != nil {
		return sentinelVerify{}, err
	}
	check := sentinelVerify{Anchor: anchor, Accounts: accountsOn(accounts), Until: until, Head: head}
	if _, err := check.parse(); err != nil {
		return sentinelVerify{}, err
	}
	return check, nil
}

// installSentinelBinary puts the CLI at sentinelBinary: the given build, or
// the release of this CLI's own version.
func installSentinelBinary(ctx context.Context, raw, client remote.Client, binary string) error {
	if binary != "" {
		return uploadBinary(ctx, raw, client, binary)
	}
	return downloadRelease(ctx, client)
}

// deploySentinelService makes the sentinel's key and installs its service,
// with the binary already in place, and returns its public key: the
// machine's own sentinel (w nil), or the sentinel of one workspace, which
// runs as its account and keeps its key in that account's home.
func deploySentinelService(ctx context.Context, client remote.Client, name string, w *config.Workspace, hubs []hubTarget, extra []string) (string, error) {
	kernel, err := client.Run(ctx, remote.UnameCommand)
	if err != nil {
		return "", fmt.Errorf("reading which system the machine runs: %w", err)
	}
	goos := "linux"
	if strings.TrimSpace(kernel) == remote.KernelDarwin {
		goos = "darwin"
	}
	svc := rootService(goos)
	as := ""
	if w != nil {
		account := w.LinuxUser()
		if err := config.ValidAccountName(account); err != nil {
			return "", err
		}
		home, err := client.Run(ctx, accountHome(account))
		if err != nil || !strings.HasPrefix(strings.TrimSpace(home), "/") {
			return "", fmt.Errorf("finding the home of %s on the machine: %v", account, err)
		}
		svc = workspaceService(w.Name, account, strings.TrimSpace(home))
		as = "sudo -n -H -u " + sentinelQuote(account) + " "
	}
	state := svc.state
	env := as + "env " + device.EnvVar + "=" + sentinelQuote(state) + " " + sentinelBinary
	if _, err := client.Run(ctx, as+"mkdir -p "+sentinelQuote(state)+" && "+as+"chmod 700 "+sentinelQuote(state)+
		" && "+env+" device name "+sentinelQuote(name)+" >/dev/null"); err != nil {
		return "", fmt.Errorf("naming the sentinel: %w", err)
	}
	out, err := client.Run(ctx, env+" --format json device show")
	if err != nil {
		return "", fmt.Errorf("reading the sentinel's key: %w", err)
	}
	var info deviceInfo
	if err := json.Unmarshal([]byte(out), &info); err != nil || info.PublicKey == "" {
		return "", fmt.Errorf("reading the sentinel's key from %q", strings.TrimSpace(out))
	}
	script, err := installScriptFor(goos, svc, hubs, extra)
	if err != nil {
		return "", err
	}
	if _, err := client.Run(ctx, script); err != nil {
		return "", fmt.Errorf("installing the sentinel service: %w", err)
	}
	return info.PublicKey, nil
}

// accountHome prints an account's home on Linux or macOS.
func accountHome(account string) string {
	q := sentinelQuote(account)
	return "h=$(getent passwd " + q + " 2>/dev/null | cut -d: -f6); " +
		"[ -n \"$h\" ] || h=$(dscl . -read /Users/" + q + " NFSHomeDirectory 2>/dev/null | sed 's/^NFSHomeDirectory: //'); " +
		"printf '%s' \"$h\""
}

// uploadBinary copies the CLI to the machine's temporary folder as the admin
// login, then installs it at sentinelBinary as root.
func uploadBinary(ctx context.Context, raw, root remote.Client, path string) error {
	body, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "devmachine", Mode: 0o755, Size: int64(len(body))}); err != nil {
		return fmt.Errorf("packing the binary: %w", err)
	}
	if _, err := tw.Write(body); err != nil {
		return fmt.Errorf("packing the binary: %w", err)
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("packing the binary: %w", err)
	}
	if err := gz.Close(); err != nil {
		return fmt.Errorf("packing the binary: %w", err)
	}
	tmp, err := raw.Run(ctx, "mktemp -d")
	if err != nil {
		return fmt.Errorf("making a temporary folder on the machine: %w", err)
	}
	tmp = strings.TrimSpace(tmp)
	if err := raw.Upload(ctx, tmp, &buf); err != nil {
		return fmt.Errorf("copying the binary to the machine: %w", err)
	}
	dest := sentinelQuote(sentinelBinary)
	if _, err := root.Run(ctx, "set -e\nt="+sentinelQuote(tmp)+"\ntrap 'rm -rf \"$t\"' EXIT\n"+placeLibexec()+"install -o root -g 0 -m 0755 "+
		sentinelQuote(tmp+"/devmachine")+" "+dest+".new; mv -f "+dest+".new "+dest+"; rm -rf "+sentinelQuote(tmp)); err != nil {
		return fmt.Errorf("installing the binary: %w", err)
	}
	return nil
}

// placeLibexec is the shell that makes the folder of sentinelBinary root's
// own before anything goes in it: the service runs the binary as root, so a
// folder anybody else can write, or one under such a folder, would let them
// swap it. It refuses a link and any parent that is not root's or that a
// group or others can write without the sticky bit.
func placeLibexec() string { return placeLibexecIn(filepath.Dir(sentinelBinary)) }

func placeLibexecIn(folder string) string {
	return `d=` + sentinelQuote(folder) + `
[ ! -L "$d" ] || { echo "$d is a link: not installing the sentinel there" >&2; exit 1; }
p=$(dirname "$d")
while [ ! -e "$p" ]; do p=$(dirname "$p"); done
p=$(cd -P "$p" && pwd -P)
check() {
  if [ -e "$1" ] && [ -n "$(find "$1" -maxdepth 0 \( ! -user 0 -o \( \( -perm -0002 -o -perm -0020 \) ! -perm -1000 \) \) -print)" ]; then
    echo "$1 must belong to root and be writable by root only, since the sentinel runs as root from under it." >&2
    echo "Fix it with: sudo chown root $1 && sudo chmod go-w $1 (on an Intel Mac, Homebrew may own it: check first). --binary does not get past this." >&2
    exit 1
  fi
}
check "$d"
while :; do
  check "$p"
  [ "$p" = / ] && break
  p=$(dirname "$p")
done
install -d -o root -g 0 -m 0755 "$d"
rm -f "$d/devmachine.new"
`
}

// checkReleaseSum is the shell that refuses $tmp/release.tar.gz unless
// $tmp/checksums.txt names $file with the same SHA-256.
const checkReleaseSum = `want=$(awk -v f="$file" '$2 == f || $2 == "*" f { print $1 }' "$tmp/checksums.txt")
got=$( (sha256sum "$tmp/release.tar.gz" 2>/dev/null || shasum -a 256 "$tmp/release.tar.gz") | awk '{ print $1 }')
if [ -z "$want" ] || [ "$got" != "$want" ]; then echo "$file does not match the release's checksums.txt: not installing it" >&2; rm -rf "$tmp"; exit 1; fi
`

// downloadRelease fetches this CLI's own release on the machine, and checks
// it against the release's checksums.txt before installing it.
func downloadRelease(ctx context.Context, client remote.Client) error {
	if version == "" || version == "dev" {
		return errors.New("this CLI is a development build, which has no release to download: give --binary")
	}
	v := strings.TrimPrefix(version, "v")
	script := `set -e
` + placeLibexec() + `os=$(uname -s | tr A-Z a-z)
arch=$(uname -m); case "$arch" in x86_64) arch=amd64 ;; aarch64) arch=arm64 ;; esac
tmp=$(mktemp -d)
base="https://github.com/mydevmachine/devmachine/releases/download/v` + v + `"
file="devmachine_` + v + `_${os}_${arch}.tar.gz"
curl -fsSL -o "$tmp/release.tar.gz" "$base/$file" || { echo "the machine could not download $base/$file: give --binary" >&2; rm -rf "$tmp"; exit 1; }
curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt" || { echo "the machine could not download $base/checksums.txt: give --binary" >&2; rm -rf "$tmp"; exit 1; }
` + checkReleaseSum + `tar -xzf "$tmp/release.tar.gz" -C "$tmp" devmachine
install -o root -g 0 -m 0755 "$tmp/devmachine" ` + sentinelBinary + `.new
mv -f ` + sentinelBinary + `.new ` + sentinelBinary + `
rm -rf "$tmp"
`
	if _, err := client.Run(ctx, script); err != nil {
		return fmt.Errorf("downloading the release on the machine: %w", err)
	}
	return nil
}

// trustSentinel puts the sentinel's key in the auth file, replacing an older
// key the same machine had; in the registry instead, when this device pinned
// one.
func trustSentinel(cmd *cobra.Command, dir, name, key string) error {
	return trustSentinelAs(cmd, dir, sentinelIdentity{Name: name}, key)
}

// sentinelIdentity is what a sentinel's key is trusted as: a name, and for a
// workspace's sentinel its machine and workspace.
type sentinelIdentity struct {
	Name, Machine, Workspace string
}

func trustSentinelAs(cmd *cobra.Command, dir string, id sentinelIdentity, key string) error {
	name := id.Name
	r, err := openRegistryIn(dir, cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	if r != nil {
		return trustSentinelInRegistry(cmd, r, id, key)
	}
	f, err := auth.Read(dir)
	if err != nil {
		return err
	}
	if d, ok := f.Named(name); ok {
		if strings.TrimSpace(d.Key) == strings.TrimSpace(key) {
			return nil
		}
		f.Remove(name)
	}
	if err := f.Add(auth.Device{Name: name, Role: auth.Sentinel, Key: key, Added: now().UTC(), Machine: id.Machine, Workspace: id.Workspace}); err != nil {
		return err
	}
	if err := auth.Write(dir, f); err != nil {
		return err
	}
	repo.AutoCommit(cmd.Context(), dir, "chore(config): trust sentinel "+name)
	return nil
}

func trustSentinelInRegistry(cmd *cobra.Command, r *registry, id sentinelIdentity, key string) error {
	name, machine := id.Name, id.Machine
	if machine == "" {
		machine = name
	}
	r.refresh(cmd.Context())
	st, err := r.store.State()
	if err != nil {
		return err
	}
	old, had := st.Named(name)
	if had {
		if strings.TrimSpace(old.Key) == strings.TrimSpace(key) {
			return nil
		}
		if err := r.write(cmd.Context(), trust.OpRemove, &trust.Device{Name: name}); err != nil {
			return err
		}
	}
	err = r.write(cmd.Context(), trust.OpAdd, &trust.Device{Name: name, Role: auth.Sentinel, Machine: machine, Workspace: id.Workspace, Key: strings.TrimSpace(key)})
	if err != nil && had {
		if back := r.write(cmd.Context(), trust.OpAdd, &old.Device); back != nil {
			return fmt.Errorf("trusting the new key of %s: %w; and putting its old key back: %v, so it is trusted under neither", name, err, back)
		}
		return fmt.Errorf("trusting the new key of %s: %w; its old key is trusted again", name, err)
	}
	return err
}

// userName is the plist key that runs a LaunchDaemon as an account: a
// LaunchAgent would wait for that account to log in at the screen, which the
// account of a workspace on a server never does.
func userName(account string, x func(string) string) string {
	if account == "" {
		return ""
	}
	return "\n<key>UserName</key><string>" + x(account) + "</string>"
}

// watchMachine reads the machine every interval and hands watch each reading
// that differs from the last in what a client shows.
func watchMachine(ctx context.Context, live *stats.Live, watch *sentinel.Watch, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	var last stats.Machine
	first := true
	for {
		m := live.Sample(ctx)
		if first || stats.Changed(last, m) {
			if body, err := json.Marshal(m); err == nil {
				watch.Set(body)
				last, first = m, false
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// watchRepositories looks every interval for repositories that moved, and
// queues them on watch.
func watchRepositories(ctx context.Context, w *gitwatch.Watcher, watch *sentinel.Watch, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		var changes []hub.GitChange
		for _, c := range w.Pass(ctx) {
			changes = append(changes, hub.GitChange{Path: c.Path, Owner: c.Owner, Changed: c.Changed})
		}
		watch.AddGit(changes)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// cutOverNote says where the hub's own commands stand against the cut-over.
func cutOverNote(until string, at time.Time) string {
	if t, err := time.Parse(time.RFC3339, until); err == nil && !at.Before(t) {
		return "the hub's own commands stopped running at " + until
	}
	return "the hub's own commands run until " + until
}
