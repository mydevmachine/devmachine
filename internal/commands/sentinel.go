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
	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
)

const (
	sentinelBinary     = "/usr/local/bin/devmachine"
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
	var hubURL, hubKey string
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
			pinned, err := parseHubKey(hubKey)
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
			cmd.PrintErrf("Sentinel for %s, answering as %s.\n", hubURL, current.Username)
			return sentinel.Run(ctx, sentinel.Options{
				Hub: hubURL, Signer: signer, HubKey: pinned, Machine: state.Name,
				Version: version, Handle: ops.Handle, Log: cmd.ErrOrStderr(),
				Stats: func(ctx context.Context) (any, error) { return stats.Collect(ctx, local) },
			})
		},
	}
	c.Flags().StringVar(&hubURL, "hub", "", "the hub's URL, such as http://100.64.0.1:7433")
	c.Flags().StringVar(&hubKey, "hub-key", "", "the hub's public key: only requests it signed are run")
	_ = c.MarkFlagRequired("hub")
	_ = c.MarkFlagRequired("hub-key")
	return c
}

func newSentinelInstallCmd() *cobra.Command {
	var hubURL, hubKey string
	c := &cobra.Command{
		Use:   "install",
		Short: "Run the sentinel as a system service on this machine (as root)",
		Long: "On Linux it writes a systemd unit, on macOS a LaunchDaemon, both running `" + sentinelBinary +
			" sentinel run`. The sentinel keeps its key and lock in " + sentinelStateLinux + " (Linux) or " +
			sentinelStateMac + " (macOS).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			script, err := installScript(runtime.GOOS, hubURL, hubKey)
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
	c.Flags().StringVar(&hubURL, "hub", "", "the hub's URL")
	c.Flags().StringVar(&hubKey, "hub-key", "", "the hub's public key")
	_ = c.MarkFlagRequired("hub")
	_ = c.MarkFlagRequired("hub-key")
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

func installScript(goos, hubURL, hubKey string) (string, error) {
	if err := checkHubURL(hubURL); err != nil {
		return "", err
	}
	pub, err := parseHubKey(hubKey)
	if err != nil {
		return "", err
	}
	key := pub.Type() + " " + base64.StdEncoding.EncodeToString(pub.Marshal())
	q := sentinelQuote
	switch goos {
	case "linux":
		unit := "[Unit]\nDescription=Devmachine sentinel\nAfter=network-online.target\nWants=network-online.target\n\n" +
			"[Service]\nEnvironment=" + device.EnvVar + "=" + sentinelStateLinux + "\n" +
			"ExecStart=" + sentinelBinary + " sentinel run --hub " + hubURL + " --hub-key \"" + key + "\"\n" +
			"Restart=always\nRestartSec=5\n\n[Install]\nWantedBy=multi-user.target\n"
		return "set -e\nmkdir -p " + q(sentinelStateLinux) + "\nchmod 700 " + q(sentinelStateLinux) +
			"\nprintf '%s' " + q(unit) + " > " + sentinelUnit +
			"\nsystemctl daemon-reload\nsystemctl enable devmachine-sentinel >/dev/null 2>&1\nsystemctl restart devmachine-sentinel\n", nil
	case "darwin":
		x := func(v string) string {
			var b strings.Builder
			_ = xml.EscapeText(&b, []byte(v))
			return b.String()
		}
		plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + sentinelLabel + `</string>
<key>ProgramArguments</key><array><string>` + sentinelBinary + `</string><string>sentinel</string><string>run</string><string>--hub</string><string>` + x(hubURL) + `</string><string>--hub-key</string><string>` + x(key) + `</string></array>
<key>EnvironmentVariables</key><dict><key>` + device.EnvVar + `</key><string>` + x(sentinelStateMac) + `</string></dict>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
</dict></plist>
`
		return "set -e\nmkdir -p " + q(sentinelStateMac) + "\nchmod 700 " + q(sentinelStateMac) +
			"\nprintf '%s' " + q(plist) + " > " + sentinelPlist +
			"\nlaunchctl bootout system/" + sentinelLabel + " 2>/dev/null || true\nlaunchctl bootstrap system " + sentinelPlist + "\n", nil
	}
	return "", fmt.Errorf("a sentinel runs on Linux or macOS, not %s", goos)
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
		hubURL string
		hubKey string
		binary string
	)
	c := &cobra.Command{
		Use:   "deploy <machine>",
		Short: "Set up a sentinel on a machine over SSH and trust its key",
		Long: "It copies the CLI to " + sentinelBinary + " on the machine, makes the sentinel's key " +
			"there, trusts that key in " + auth.FileName + " as the machine's sentinel, and installs the " +
			"service pointed at --hub. --binary is the CLI built for the machine's system; without it, " +
			"the release of this CLI's own version is downloaded on the machine.\n\n" +
			"The private key never leaves the machine. Run it again to point a sentinel at a new hub.",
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
			if err := checkHubURL(hubURL); err != nil {
				return err
			}
			if hubKey == "" {
				h, _, err := readHubHolder(dir)
				if err != nil {
					return err
				}
				if h.Key == "" {
					return errors.New("no hub key: give --hub-key, or run `hub takeover` on the hub first, which records it in " + hubFileName)
				}
				hubKey = h.Key
			}
			if _, err := parseHubKey(hubKey); err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
			defer cancel()
			client, _, err := dialAdmin(ctx, m)
			if err != nil {
				return err
			}
			defer client.Close()
			key, err := deploySentinel(ctx, client, m.Name, hubURL, hubKey, binary)
			if err != nil {
				return err
			}
			if err := trustSentinel(cmd, dir, m.Name, key); err != nil {
				return err
			}
			cmd.Printf("The sentinel on %s answers %s.\n", m.Name, hubURL)
			return nil
		},
	}
	c.Flags().StringVar(&hubURL, "hub", "", "the hub's URL as the machine reaches it")
	c.Flags().StringVar(&hubKey, "hub-key", "", "the hub's public key (default: the one in "+hubFileName+")")
	c.Flags().StringVar(&binary, "binary", "", "the devmachine binary built for the machine")
	_ = c.MarkFlagRequired("hub")
	return c
}

// deploySentinel puts the binary and the service on the machine and returns
// the sentinel's public key.
func deploySentinel(ctx context.Context, client remote.Client, name, hubURL, hubKey, binary string) (string, error) {
	if binary != "" {
		if err := uploadBinary(ctx, client, binary); err != nil {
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
	script, err := installScript(goos, hubURL, hubKey)
	if err != nil {
		return "", err
	}
	if _, err := client.Run(ctx, script); err != nil {
		return "", fmt.Errorf("installing the sentinel service: %w", err)
	}
	return info.PublicKey, nil
}

func uploadBinary(ctx context.Context, client remote.Client, path string) error {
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
	if err := client.Upload(ctx, "/usr/local/bin", &buf); err != nil {
		return fmt.Errorf("copying the binary to the machine: %w", err)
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
curl -fsSL "https://github.com/mydevmachine/devmachine/releases/download/v` + v + `/devmachine_` + v + `_${os}_${arch}.tar.gz" | tar -xz -C "$tmp" devmachine
install -m 0755 "$tmp/devmachine" ` + sentinelBinary + `
rm -rf "$tmp"
`
	if _, err := client.Run(ctx, script); err != nil {
		return fmt.Errorf("downloading the release on the machine: %w", err)
	}
	return nil
}

// trustSentinel puts the sentinel's key in the auth file, replacing an older
// key the same machine had.
func trustSentinel(cmd *cobra.Command, dir, name, key string) error {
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
