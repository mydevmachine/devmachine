package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/mydevmachine/devmachine/internal/trust"
	"github.com/spf13/cobra"
)

const (
	hubStateLinux = "/var/lib/devmachine-hub"
	hubStateMac   = "/Library/Application Support/devmachine-hub"
	hubUnit       = "/etc/systemd/system/devmachine-hub.service"
	hubPlist      = "/Library/LaunchDaemons/sh.mydevmachine.hub.plist"
	hubLabel      = "sh.mydevmachine.hub"
	// defaultHubPort is the port a deployed hub answers on, on loopback and
	// on the machine's tailnet address. 7433 is `remote serve`'s.
	defaultHubPort = 7533
)

// tailscaleFind finds the tailscale CLI on Linux and in the macOS app.
const tailscaleFind = `ts=$(command -v tailscale || true); ` +
	`[ -n "$ts" ] || [ ! -x /Applications/Tailscale.app/Contents/MacOS/tailscale ] || ts=/Applications/Tailscale.app/Contents/MacOS/tailscale; ` +
	`[ -n "$ts" ] || { echo "tailscale is not installed on this machine" >&2; exit 3; }; `

// hubPlace is where a hub lives on a machine.
type hubPlace struct {
	GOOS  string
	State string
	User  string
	Port  int
	// Anchor, when this device pinned one, makes the hub trust the
	// registry instead of auth.yml.
	Anchor string
	// Head is the registry's last entry as this device verified it: the
	// hub's log takes no branch without it.
	Head string
}

func (p hubPlace) config() string { return p.State + "/config" }
func (p hubPlace) gitKey() string { return p.State + "/git_ed25519" }
func (p hubPlace) listen() string { return "127.0.0.1:" + strconv.Itoa(p.Port) }

// hubServiceScript writes the hub's service and (re)starts it. Every value in
// it comes from the configuration or a checked flag; quoting still keeps a
// space in a path from splitting it.
func hubServiceScript(p hubPlace) (string, error) {
	if !safeUser.MatchString(p.User) {
		return "", fmt.Errorf("%q is not an account name this can install a service for", p.User)
	}
	if p.Port < 1 || p.Port > 65535 {
		return "", fmt.Errorf("%d is not a port", p.Port)
	}
	q := sentinelQuote
	args := []string{sentinelBinary, "hub", "serve", "--listen", p.listen(), "--git-sync", "1m"}
	if p.Anchor != "" {
		if !validAnchor.MatchString(p.Anchor) {
			return "", fmt.Errorf("%q is not an anchor", p.Anchor)
		}
		args = append(args, "--trust-anchor", p.Anchor)
		if p.Head != "" {
			if _, err := trust.ParseHead(p.Head); err != nil {
				return "", err
			}
			args = append(args, "--trust-head", p.Head)
		}
	}
	switch p.GOOS {
	case "linux":
		unit := "[Unit]\nDescription=Devmachine hub\nAfter=network-online.target\nWants=network-online.target\n\n" +
			"[Service]\nUser=" + p.User + "\n" +
			"Environment=" + device.EnvVar + "=" + p.State + "\n" +
			"Environment=" + config.EnvVar + "=" + p.config() + "\n" +
			"ExecStart=" + strings.Join(args, " ") + "\n" +
			"Restart=always\nRestartSec=5\n\n[Install]\nWantedBy=multi-user.target\n"
		return "set -e\nprintf '%s' " + q(unit) + " > " + hubUnit +
			"\nsystemctl daemon-reload\nsystemctl enable devmachine-hub >/dev/null 2>&1\nsystemctl restart devmachine-hub\n", nil
	case "darwin":
		x := xmlText
		var program strings.Builder
		for _, a := range args {
			program.WriteString("<string>" + x(a) + "</string>")
		}
		plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + hubLabel + `</string>
<key>UserName</key><string>` + x(p.User) + `</string>
<key>ProgramArguments</key><array>` + program.String() + `</array>
<key>EnvironmentVariables</key><dict><key>` + device.EnvVar + `</key><string>` + x(p.State) + `</string><key>` +
			config.EnvVar + `</key><string>` + x(p.config()) + `</string><key>PATH</key><string>/usr/bin:/bin:/usr/sbin:/sbin:/usr/local/bin:/opt/local/bin</string></dict>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
<key>StandardErrorPath</key><string>` + x(p.State+"/hub.log") + `</string>
</dict></plist>
`
		return "set -e\nprintf '%s' " + q(plist) + " > " + hubPlist +
			"\n" + relaunchDaemon(hubLabel, hubPlist), nil
	}
	return "", fmt.Errorf("a hub runs on Linux or macOS, not %s", p.GOOS)
}

func hubUninstallScript(p hubPlace) string {
	if p.GOOS == "darwin" {
		return "launchctl bootout system/" + hubLabel + " 2>/dev/null || true\nrm -f " + hubPlist +
			"\nrm -rf " + sentinelQuote(p.State) + "\n"
	}
	return "systemctl disable --now devmachine-hub >/dev/null 2>&1 || true\nrm -f " + hubUnit +
		"\nsystemctl daemon-reload\nrm -rf " + sentinelQuote(p.State) + "\n"
}

// safeUser is an account name that may go in a unit or a plist.
var safeUser = regexp.MustCompile(`^[a-z_][a-z0-9_.\-]{0,31}$`)

// githubRepo reads owner/name from a GitHub remote URL.
var githubRepo = regexp.MustCompile(`^(?:git@github\.com:|ssh://git@github\.com/|https://github\.com/)([A-Za-z0-9_.\-]+/[A-Za-z0-9_.\-]+?)(?:\.git)?/?$`)

// addDeployKey gives the hub's git key write access to the configuration's
// GitHub repository with the gh CLI. It is a seam for tests.
var addDeployKey = func(ctx context.Context, remoteURL, title, key string) error {
	m := githubRepo.FindStringSubmatch(remoteURL)
	if m == nil {
		return fmt.Errorf("the configuration's remote %s is not on GitHub", remoteURL)
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return errors.New("the gh CLI is not installed")
	}
	list, err := exec.CommandContext(ctx, "gh", "repo", "deploy-key", "list", "-R", m[1], "--json", "key").Output()
	if err != nil {
		return fmt.Errorf("listing the deploy keys of %s: %w", m[1], err)
	}
	fields := strings.Fields(key)
	if len(fields) >= 2 && strings.Contains(string(list), fields[1]) {
		return nil
	}
	f, err := os.CreateTemp("", "devmachine-hub-key-*.pub")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(key + "\n"); err != nil {
		return err
	}
	_ = f.Close()
	out, err := exec.CommandContext(ctx, "gh", "repo", "deploy-key", "add", f.Name(), "-R", m[1], "--allow-write", "--title", title).CombinedOutput()
	if err != nil {
		return fmt.Errorf("adding the deploy key to %s: %v: %s", m[1], err, strings.TrimSpace(string(out)))
	}
	return nil
}

func newHubDeployCmd(opts *options) *cobra.Command {
	var (
		binary string
		port   int
	)
	c := &cobra.Command{
		Use:   "deploy <machine>",
		Short: "Run a hub on a machine, as its admin login, and add it to the network's hubs",
		Long: "Over SSH it copies the CLI to " + sentinelBinary + ", makes the hub's own key, clones the " +
			"configuration's repository with a key of its own (given write access on GitHub through `gh`), " +
			"runs `hub serve --git-sync` as a service under the machine's admin login, and puts it on the " +
			"machine's tailnet address with `tailscale serve`. Then it records the hub in " + hubFileName +
			" and pushes, so other hubs and devices see it. Run `sentinel deploy` for each machine " +
			"afterwards, so the sentinels reach this hub too.\n\n" +
			"Run it again to update the binary or move the port; the keys and the clone stay.",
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
				return errors.New("this computer is that machine: run `devmachine hub serve` and `hub join` here instead")
			}
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			if config.IsSplit(dir) {
				return errors.New("the configuration is split, and a hub reads it from its git clone, which has no " +
					config.PrivateFileName + ": hubs do not hold the private layer yet, `devmachine config join` first")
			}
			remoteURL, err := repo.HasRemote(cmd.Context(), dir)
			if err != nil || remoteURL == "" {
				return errors.New("the configuration has no git remote: the hub clones it from there; `devmachine setup git` sets one")
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Minute)
			defer cancel()
			raw, _, err := dial(ctx, m, "")
			if err != nil {
				return err
			}
			defer raw.Close()
			root := elevate(raw)
			entry, err := deployHub(ctx, cmd, raw, root, m, dir, remoteURL, binary, port)
			if err != nil {
				return err
			}
			r, err := openRegistry(opts, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			if r != nil {
				r.hubs = []hubEntry{entry}
				if !waitForHub(ctx, entry.Address) || r.push(ctx) != 1 {
					return fmt.Errorf("the hub on %s runs with the registry's anchor but did not take its log, so it trusts nobody yet: run `devmachine auth registry push`", m.Name)
				}
				cmd.Printf("The hub on %s trusts the registry anchored at %s.\n", m.Name, r.anchor)
			}
			cmd.Printf("The hub on %s answers at %s. Run `devmachine sentinel deploy <machine>` for each machine so its sentinel reaches it.\n", m.Name, entry.Address)
			return nil
		},
	}
	c.Flags().StringVar(&binary, "binary", "", "the devmachine binary built for the machine (default: this CLI's release)")
	c.Flags().IntVar(&port, "port", defaultHubPort, "the port the hub answers on")
	return c
}

// deployHub does the steps of `hub deploy` in order: binary, keys, the
// hub.yml entry (pushed), the clone, the service, tailscale serve.
func deployHub(ctx context.Context, cmd *cobra.Command, raw, root remote.Client, m config.Machine, dir, remoteURL, binary string, port int) (hubEntry, error) {
	kernel, err := raw.Run(ctx, remote.UnameCommand)
	if err != nil {
		return hubEntry{}, fmt.Errorf("reading which system the machine runs: %w", err)
	}
	p := hubPlace{GOOS: "linux", State: hubStateLinux, User: m.User, Port: port}
	stateDir, err := device.Dir()
	if err != nil {
		return hubEntry{}, err
	}
	if p.Anchor, err = readAnchor(stateDir); err != nil {
		return hubEntry{}, err
	}
	if p.Anchor != "" {
		if p.Head, err = registryHead(stateDir, p.Anchor); err != nil {
			return hubEntry{}, err
		}
	}
	if strings.TrimSpace(kernel) == remote.KernelDarwin {
		p.GOOS, p.State = "darwin", hubStateMac
	}
	if err := keepHubAnchor(ctx, root, m.Name, p); err != nil {
		return hubEntry{}, err
	}
	if p.User == "" {
		who, err := raw.Run(ctx, "id -un")
		if err != nil {
			return hubEntry{}, fmt.Errorf("reading the admin login: %w", err)
		}
		p.User = strings.TrimSpace(who)
	}
	if _, err := hubServiceScript(p); err != nil {
		return hubEntry{}, err
	}
	cmd.PrintErrf("Copying the CLI to %s on %s...\n", sentinelBinary, m.Name)
	if binary != "" {
		if err := uploadBinary(ctx, raw, root, binary); err != nil {
			return hubEntry{}, err
		}
	} else if err := downloadRelease(ctx, root); err != nil {
		return hubEntry{}, err
	}

	q := sentinelQuote
	env := device.EnvVar + "=" + q(p.State) + " " + config.EnvVar + "=" + q(p.config()) + " " + sentinelBinary
	if _, err := root.Run(ctx, "set -e; mkdir -p "+q(p.State)+"; chown "+q(p.User)+" "+q(p.State)+"; chmod 700 "+q(p.State)); err != nil {
		return hubEntry{}, fmt.Errorf("making %s: %w", p.State, err)
	}
	asUser := func(script string) (string, error) {
		if p.User == "root" || strings.TrimSpace(m.User) == p.User {
			return raw.Run(ctx, script)
		}
		return root.Run(ctx, "sudo -n -H -u "+q(p.User)+" sh -c "+q(script))
	}
	name := m.Name + "-hub"
	out, err := asUser("set -e; " + env + " device name " + q(name) + " >/dev/null; " + env + " --format json device show")
	if err != nil {
		return hubEntry{}, fmt.Errorf("making the hub's key: %w", err)
	}
	var info deviceInfo
	if err := json.Unmarshal([]byte(out), &info); err != nil || info.PublicKey == "" {
		return hubEntry{}, fmt.Errorf("reading the hub's key from %q", strings.TrimSpace(out))
	}
	gitPub, err := asUser("set -e; [ -f " + q(p.gitKey()) + " ] || ssh-keygen -q -t ed25519 -N '' -C " + q("devmachine hub on "+m.Name) +
		" -f " + q(p.gitKey()) + "; cat " + q(p.gitKey()+".pub"))
	if err != nil {
		return hubEntry{}, fmt.Errorf("making the hub's git key: %w", err)
	}
	gitPub = strings.TrimSpace(gitPub)
	if err := addDeployKey(ctx, remoteURL, "devmachine hub on "+m.Name, gitPub); err != nil {
		return hubEntry{}, fmt.Errorf("%w\nGive this key write access to %s as a deploy key, then run `hub deploy` again:\n%s", err, remoteURL, gitPub)
	}

	address, err := tailnetAddress(ctx, raw, p.Port)
	if err != nil {
		return hubEntry{}, err
	}
	entry := hubEntry{Name: name, Address: address, Key: strings.TrimSpace(info.PublicKey), Since: now().UTC()}

	cmd.PrintErrf("Cloning the configuration on %s...\n", m.Name)
	// git runs core.sshCommand through a shell: the double quotes keep the
	// space in macOS's "Application Support" inside one argument.
	ssh := `ssh -i "` + p.gitKey() + `" -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile="` + p.State + `/known_hosts"`
	clone := "set -e; cfg=" + q(p.config()) + "; " +
		"if [ -d \"$cfg/.git\" ]; then git -C \"$cfg\" pull -q --ff-only; " +
		"else GIT_SSH_COMMAND=" + q(ssh) + " git clone -q " + q(remoteURL) + " \"$cfg\"; fi; " +
		"git -C \"$cfg\" config core.sshCommand " + q(ssh) + "; " +
		"git -C \"$cfg\" config user.name " + q("devmachine hub on "+m.Name) + "; " +
		"git -C \"$cfg\" config user.email " + q("hub@"+m.Name+".devmachine.invalid") + "; " +
		"git -C \"$cfg\" config commit.gpgsign false"
	if _, err := asUser(clone); err != nil {
		return hubEntry{}, fmt.Errorf("cloning the configuration: %w", err)
	}
	script, err := hubServiceScript(p)
	if err != nil {
		return hubEntry{}, err
	}
	if _, err := root.Run(ctx, script); err != nil {
		return hubEntry{}, fmt.Errorf("installing the hub service: %w", err)
	}
	portText := strconv.Itoa(p.Port)
	if _, err := tailscaleClient(p.GOOS, raw, root).Run(ctx, tailscaleFind+`"$ts" serve --bg --tcp=`+portText+` tcp://127.0.0.1:`+portText+` >/dev/null`); err != nil {
		return hubEntry{}, fmt.Errorf("putting the hub on the tailnet: %w", err)
	}
	// Recorded last: a hub that never came up is never in the list that
	// sentinels and clients try.
	if err := updateHubs(ctx, dir, "chore(config): add hub "+name, func(f *hubFile) error {
		f.put(entry)
		return nil
	}); err != nil {
		return hubEntry{}, err
	}
	return entry, nil
}

// tailscaleClient is who may change `tailscale serve`: root on Linux, where
// the admin login may not be tailscale's operator, and the admin login on
// macOS, where the CLI talks to the Tailscale app of the logged-in account.
func tailscaleClient(goos string, raw, root remote.Client) remote.Client {
	if goos == "darwin" {
		return raw
	}
	return root
}

// tailnetAddress is http://<the machine's tailnet IPv4>:port.
func tailnetAddress(ctx context.Context, c remote.Client, port int) (string, error) {
	out, err := c.Run(ctx, tailscaleFind+`"$ts" ip -4`)
	if err != nil {
		return "", fmt.Errorf("reading the machine's tailnet address: %w", err)
	}
	ip := strings.TrimSpace(strings.SplitN(strings.TrimSpace(out), "\n", 2)[0])
	address := "http://" + ip + ":" + strconv.Itoa(port)
	if err := checkHubURL(address); err != nil {
		return "", fmt.Errorf("the machine's tailnet address %q: %w", ip, err)
	}
	return address, nil
}

func newHubUndeployCmd(opts *options) *cobra.Command {
	var port int
	return func() *cobra.Command {
		c := &cobra.Command{
			Use:   "undeploy <machine>",
			Short: "Stop a machine's hub, remove it and take it out of the network's hubs",
			Long: "It stops the service, takes the port off the tailnet, removes the hub's keys and clone, " +
				"and removes it from " + hubFileName + ". The deploy key stays on GitHub: remove it there. " +
				"Run `sentinel deploy` again for each machine so sentinels stop trying it.",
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
				dir, _, err := config.Dir(opts.configDir)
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
				kernel, err := raw.Run(ctx, remote.UnameCommand)
				if err != nil {
					return fmt.Errorf("reading which system the machine runs: %w", err)
				}
				p := hubPlace{GOOS: "linux", State: hubStateLinux}
				if strings.TrimSpace(kernel) == remote.KernelDarwin {
					p.GOOS, p.State = "darwin", hubStateMac
				}
				// A port that was never served is fine; any other failure is not.
				off := tailscaleFind + `out=$("$ts" serve --tcp=` + strconv.Itoa(port) + ` off 2>&1) || case "$out" in *"not found"*|*"does not exist"*|*"no "*) ;; *) echo "$out" >&2; exit 1 ;; esac`
				if _, err := tailscaleClient(p.GOOS, raw, elevate(raw)).Run(ctx, off); err != nil {
					return fmt.Errorf("taking the hub off the tailnet: %w", err)
				}
				if _, err := elevate(raw).Run(ctx, hubUninstallScript(p)); err != nil {
					return fmt.Errorf("removing the hub service: %w", err)
				}
				name := m.Name + "-hub"
				if err := updateHubs(ctx, dir, "chore(config): remove hub "+name, func(f *hubFile) error {
					f.remove(name)
					return nil
				}); err != nil {
					return err
				}
				cmd.Printf("The hub on %s is gone. Remove its deploy key from the repository's settings on GitHub.\n", m.Name)
				return nil
			},
		}
		c.Flags().IntVar(&port, "port", defaultHubPort, "the port the hub answered on")
		return c
	}()
}

// xmlText escapes a value for a plist.
func xmlText(v string) string {
	var b strings.Builder
	for _, r := range v {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// waitForHub gives a hub just restarted a moment to answer.
func waitForHub(ctx context.Context, address string) bool {
	for i := 0; i < 30; i++ {
		if _, err := fetchHead(ctx, address); err == nil {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
	return false
}

// keepHubAnchor refuses to write a hub's service without the anchor it
// already runs with: deploying from a device that pinned none would turn
// the hub back to trusting auth.yml, and a different anchor would make it
// trust another network.
func keepHubAnchor(ctx context.Context, root remote.Client, machine string, p hubPlace) error {
	file := hubUnit
	if p.GOOS == "darwin" {
		file = hubPlist
	}
	out, _ := root.Run(ctx, "cat "+sentinelQuote(file)+" 2>/dev/null || true")
	running := ""
	if m := runningAnchor.FindStringSubmatch(out); m != nil {
		running = m[1]
	}
	switch {
	case running == "" || running == p.Anchor:
		return nil
	case p.Anchor == "":
		return fmt.Errorf("the hub on %s trusts the registry anchored at %s, and this device pinned none: deploy it from a device that did", machine, running)
	default:
		return fmt.Errorf("the hub on %s trusts the registry anchored at %s, not this device's %s", machine, running, p.Anchor)
	}
}

var runningAnchor = regexp.MustCompile(`--trust-anchor(?:\s+|</string>\s*<string>)([0-9a-f]{64})`)
