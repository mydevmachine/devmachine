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
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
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
			current, err := user.Current()
			if err != nil {
				return fmt.Errorf("finding the account the sentinel runs as: %w", err)
			}
			local := remote.Local()
			ops := sentinel.Ops{Local: local, Current: current.Username, Lock: sentinel.NewLock(dir)}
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
				cmd.PrintErrf("Changes run only with the signature of a device in the trust registry %s.\n", check.Anchor)
			}
			// One connection per hub, all answering through the same ops and
			// lock: a request from either hub waits for the other's to finish.
			errs := make(chan error, len(hubs))
			for _, h := range hubs {
				pinned, _ := parseHubKey(h.Key)
				cmd.PrintErrf("Sentinel for %s, answering as %s.\n", h.URL, current.Username)
				go func() {
					errs <- sentinel.Run(ctx, sentinel.Options{
						Hub: h.URL, Signer: signer, HubKey: pinned, Machine: state.Name,
						Version: version, Handle: ops.Handle, Log: cmd.ErrOrStderr(), Verifies: verified,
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
	verifyFlags(c, &check)
	return c
}

// verifyFlags are the flags that turn on the check of the asking device. They
// stay hidden until the trust registry is released.
func verifyFlags(c *cobra.Command, check *sentinelVerify) {
	c.Flags().StringVar(&check.Anchor, "trust-anchor", "", "run a change only when a device in the trust registry with this anchor signed it")
	c.Flags().StringArrayVar(&check.Accounts, "account", nil, "a workspace on this machine and its account, as workspace=account; repeat for each")
	c.Flags().StringVar(&check.Until, "hub-commands-until", "", "when the hub's own commands stop being run, such as 2027-02-01T00:00:00Z (default: never)")
	for _, f := range []string{"trust-anchor", "account", "hub-commands-until"} {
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
	return &cobra.Command{
		Use:   "uninstall",
		Short: "Stop the sentinel service and remove it, its key and its lock (as root)",
		Long: "It leaves " + sentinelBinary + " in place: the CLI may be there for other reasons. " +
			"Take the sentinel out of the network's trust with `devmachine auth rm <machine>`.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := remote.Local().Run(cmd.Context(), uninstallScript(runtime.GOOS)); err != nil {
				return fmt.Errorf("removing the sentinel service: %w", err)
			}
			cmd.Println("The sentinel is gone from this machine.")
			return nil
		},
	}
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

func installScript(goos string, targets []hubTarget, extra []string) (string, error) {
	urls := make([]string, len(targets))
	keys := make([]string, len(targets))
	for i, t := range targets {
		urls[i], keys[i] = t.URL, t.Key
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
	switch goos {
	case "linux":
		unit := "[Unit]\nDescription=Devmachine sentinel\nAfter=network-online.target\nWants=network-online.target\n\n" +
			"[Service]\nEnvironment=" + device.EnvVar + "=" + sentinelStateLinux + "\n" +
			"ExecStart=" + sentinelBinary + " sentinel run" + unitArgs + "\n" +
			"Restart=always\nRestartSec=5\n\n[Install]\nWantedBy=multi-user.target\n"
		return "set -e\nmkdir -p " + q(sentinelStateLinux) + "\nchmod 700 " + q(sentinelStateLinux) +
			"\nprintf '%s' " + q(unit) + " > " + sentinelUnit +
			"\nsystemctl daemon-reload\nsystemctl enable devmachine-sentinel >/dev/null 2>&1\nsystemctl restart devmachine-sentinel\n", nil
	case "darwin":
		plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + sentinelLabel + `</string>
<key>ProgramArguments</key><array><string>` + sentinelBinary + `</string><string>sentinel</string><string>run</string>` + plistArgs + `</array>
<key>EnvironmentVariables</key><dict><key>` + device.EnvVar + `</key><string>` + x(sentinelStateMac) + `</string></dict>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
</dict></plist>
`
		return "set -e\nmkdir -p " + q(sentinelStateMac) + "\nchmod 700 " + q(sentinelStateMac) +
			"\nprintf '%s' " + q(plist) + " > " + sentinelPlist +
			"\n" + relaunchDaemon(sentinelLabel, sentinelPlist), nil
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
		hubURLs []string
		hubKeys []string
		binary  string
		until   string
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
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
			defer cancel()
			raw, _, err := dial(ctx, m, "")
			if err != nil {
				return err
			}
			defer raw.Close()
			check, err := deployCheck(cfg, m.Name, until)
			if err != nil {
				return err
			}
			key, err := deploySentinel(ctx, raw, elevate(raw), m.Name, hubs, binary, check.args())
			if err != nil {
				return err
			}
			if err := trustSentinel(cmd, dir, m.Name, key); err != nil {
				return err
			}
			names := make([]string, len(hubs))
			for i, h := range hubs {
				names[i] = h.URL
			}
			cmd.Printf("The sentinel on %s answers %s.\n", m.Name, strings.Join(names, " and "))
			return nil
		},
	}
	c.Flags().StringArrayVar(&hubURLs, "hub", nil, "a hub's URL as the machine reaches it; repeat for each (default: the hubs in "+hubFileName+")")
	c.Flags().StringArrayVar(&hubKeys, "hub-key", nil, "that hub's public key, in the same order")
	c.Flags().StringVar(&binary, "binary", "", "the devmachine binary built for the machine")
	c.Flags().StringVar(&until, "hub-commands-until", "", "when the sentinel stops running the hub's own commands, such as 2027-02-01T00:00:00Z (default: never)")
	_ = c.Flags().MarkHidden("hub-commands-until")
	return c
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
	check := sentinelVerify{Anchor: anchor, Accounts: accountsOn(accounts), Until: until}
	if _, err := check.parse(); err != nil {
		return sentinelVerify{}, err
	}
	return check, nil
}

// deploySentinel puts the binary and the service on the machine and returns
// the sentinel's public key.
func deploySentinel(ctx context.Context, raw, client remote.Client, name string, hubs []hubTarget, binary string, extra []string) (string, error) {
	if binary != "" {
		if err := uploadBinary(ctx, raw, client, binary); err != nil {
			return "", err
		}
	} else if err := downloadRelease(ctx, client); err != nil {
		return "", err
	}
	kernel, err := client.Run(ctx, remote.UnameCommand)
	if err != nil {
		return "", fmt.Errorf("reading which system the machine runs: %w", err)
	}
	goos, state := "linux", sentinelStateLinux
	if strings.TrimSpace(kernel) == remote.KernelDarwin {
		goos, state = "darwin", sentinelStateMac
	}
	env := device.EnvVar + "=" + sentinelQuote(state) + " " + sentinelBinary
	if _, err := client.Run(ctx, "mkdir -p "+sentinelQuote(state)+" && chmod 700 "+sentinelQuote(state)+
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
	script, err := installScript(goos, hubs, extra)
	if err != nil {
		return "", err
	}
	if _, err := client.Run(ctx, script); err != nil {
		return "", fmt.Errorf("installing the sentinel service: %w", err)
	}
	return info.PublicKey, nil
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
	if _, err := root.Run(ctx, "set -e; mkdir -p "+sentinelQuote(filepath.Dir(sentinelBinary))+"; install -m 0755 "+
		sentinelQuote(tmp+"/devmachine")+" "+dest+".new; mv -f "+dest+".new "+dest+"; rm -rf "+sentinelQuote(tmp)); err != nil {
		return fmt.Errorf("installing the binary: %w", err)
	}
	return nil
}

// downloadRelease fetches this CLI's own release on the machine.
func downloadRelease(ctx context.Context, client remote.Client) error {
	if version == "" || version == "dev" {
		return errors.New("this CLI is a development build, which has no release to download: give --binary")
	}
	v := strings.TrimPrefix(version, "v")
	script := `set -e
os=$(uname -s | tr A-Z a-z)
arch=$(uname -m); case "$arch" in x86_64) arch=amd64 ;; aarch64) arch=arm64 ;; esac
tmp=$(mktemp -d)
mkdir -p "$(dirname ` + sentinelBinary + `)"
url="https://github.com/mydevmachine/devmachine/releases/download/v` + v + `/devmachine_` + v + `_${os}_${arch}.tar.gz"
curl -fsSL -o "$tmp/release.tar.gz" "$url" || { echo "the machine could not download $url: give --binary" >&2; rm -rf "$tmp"; exit 1; }
tar -xzf "$tmp/release.tar.gz" -C "$tmp" devmachine
install -m 0755 "$tmp/devmachine" ` + sentinelBinary + `.new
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
	r, err := openRegistryIn(dir, cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	if r != nil {
		return trustSentinelInRegistry(cmd, r, name, key)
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
	if err := f.Add(auth.Device{Name: name, Role: auth.Sentinel, Key: key, Added: now().UTC()}); err != nil {
		return err
	}
	if err := auth.Write(dir, f); err != nil {
		return err
	}
	repo.AutoCommit(cmd.Context(), dir, "chore(config): trust sentinel "+name)
	return nil
}

func trustSentinelInRegistry(cmd *cobra.Command, r *registry, name, key string) error {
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
	err = r.write(cmd.Context(), trust.OpAdd, &trust.Device{Name: name, Role: auth.Sentinel, Machine: name, Key: strings.TrimSpace(key)})
	if err != nil && had {
		if back := r.write(cmd.Context(), trust.OpAdd, &old.Device); back != nil {
			return fmt.Errorf("trusting the new key of %s: %w; and putting its old key back: %v, so it is trusted under neither", name, err, back)
		}
		return fmt.Errorf("trusting the new key of %s: %w; its old key is trusted again", name, err)
	}
	return err
}
