package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
	"golang.org/x/term"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/pair"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/mydevmachine/devmachine/internal/serve"
	"github.com/mydevmachine/devmachine/internal/trust"
)

// pairPoll is how often a device waiting for its approval asks again.
var pairPoll = 2 * time.Second

// pairTrustWait bounds the wait, once approved, for the hub to see the new
// trust: the configuration's next pull, or the registry's next exchange.
var pairTrustWait = 3 * time.Minute

// pairClient bounds each call, so a hub that stops answering cannot hold a
// command, or keep a revocation from the other hubs.
var pairClient = &http.Client{Timeout: 30 * time.Second}

func newPairCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "pair",
		Short: "Add a device with a single-use ticket",
		Long: "A principal makes a ticket with `pair new`, which prints a link and its QR code. The new " +
			"device runs `pair join <link>`: it makes its own key, sends the public key with the ticket, " +
			"and shows a code. The principal runs `pair approve` with the same code, which trusts the key " +
			"as `auth add` would. No private key and no lasting secret travels: a ticket is worthless once " +
			"used or expired.\n\n" +
			"The hub must run with pairing on. It is off by default until it has been reviewed.",
	}
	c.AddCommand(newPairNewCmd(opts), newPairJoinCmd(), newPairPendingCmd(opts), newPairApproveCmd(opts),
		newPairDenyCmd(opts), newPairDevicesCmd(opts), newPairRevokeCmd(opts))
	return c
}

func newPairNewCmd(opts *options) *cobra.Command {
	var (
		hubURL  string
		ttl     time.Duration
		name    string
		machine string
	)
	c := &cobra.Command{
		Use:   "new",
		Short: "Make a ticket and print its link and QR code",
		Long: "The hub keeps only the ticket's hash, for --ttl (15 minutes unless given, a day at most). A " +
			"new ticket replaces your previous one of the same kind nobody used. --name is the name the " +
			"device is trusted under unless it gives its own. The link also holds a secret the hub never " +
			"sees, which both screens' code is made from: approve on this device, which keeps it.\n\n" +
			"--machine makes a ticket that enrolls a machine instead: it prints the one line to run on it, " +
			"which installs devmachine and runs `pair join` as root. Once approved, the machine runs the " +
			"sentinel as a service, trusted for that machine.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			role := auth.Principal
			if machine != "" {
				if name != "" {
					return errors.New("a machine's sentinel is trusted under the machine's name: give --machine or --name, not both")
				}
				role, name = auth.Sentinel, machine
			}
			h, err := pairHub(opts, hubURL)
			if err != nil {
				return err
			}
			hubKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(h.Key))
			if err != nil {
				return fmt.Errorf("the hub's key in %s does not parse: %w", hubFileName, err)
			}
			ticket, err := pair.NewTicketValue()
			if err != nil {
				return err
			}
			secret, err := pair.NewTicketValue()
			if err != nil {
				return err
			}
			var t pair.Ticket
			err = signedJSON(cmd.Context(), h.Address, http.MethodPost, serve.PairPrefix+"tickets", map[string]any{
				"hash": pair.Hash(ticket), "role": role, "name": name, "ttl_seconds": int(ttl / time.Second),
			}, &t)
			if err != nil {
				return err
			}
			if err := keepPairTicket(pair.Hash(ticket), pairTicket{Secret: secret, Role: role, Name: name, Expires: t.Expires}); err != nil {
				return err
			}
			link := pair.Link{Hub: h.Address, HubKey: ssh.FingerprintSHA256(hubKey), Ticket: ticket, Secret: secret, Machine: machine != ""}.String()
			oneLine := ""
			if machine != "" {
				oneLine = "curl -fsSL " + installScriptURL + " | sh && sudo \"$(command -v devmachine)\" pair join '" + link + "'"
			}
			if opts.format == formatJSON {
				out := map[string]any{"link": link, "expires": t.Expires}
				if oneLine != "" {
					out["command"] = oneLine
				}
				return writeJSON(cmd.OutOrStdout(), out)
			}
			if machine != "" {
				cmd.Printf("On %s, as an account that can sudo, run:\n\n  %s\n\n"+
					"It works once, until %s. Then approve it here with `devmachine pair approve`.\n",
					machine, oneLine, t.Expires.Local().Format("15:04"))
				return nil
			}
			if err := writeQR(cmd.OutOrStdout(), link); err != nil {
				return err
			}
			cmd.Printf("\n%s\n\nOn the new device: devmachine pair join '<link above>'\n"+
				"It works once, until %s. Then approve it here with `devmachine pair approve`.\n",
				link, t.Expires.Local().Format("15:04"))
			return nil
		},
	}
	c.Flags().StringVar(&hubURL, "hub", "", "the hub's URL; the first in hub.yml without it")
	c.Flags().DurationVar(&ttl, "ttl", pair.DefaultTTL, "how long the ticket works")
	c.Flags().StringVar(&name, "name", "", "the name to trust the device under")
	c.Flags().StringVar(&machine, "machine", "", "enroll this machine instead of a device")
	return c
}

// installScriptURL is the installer the one line for a machine runs.
const installScriptURL = "https://mydevmachine.sh/install.sh"

type pairAnswer struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Role        auth.Role `json:"role"`
	Fingerprint string    `json:"fingerprint"`
	Expires     time.Time `json:"expires"`
	HubKey      string    `json:"hub_key"`
	Signature   string    `json:"signature"`
	// Code is made here, from the link's secret and this device's key.
	Code string `json:"-"`
}

// The seams of a machine's join, which needs root and a service manager.
var (
	geteuid          = os.Geteuid
	machineStateDir  = func() string { return rootService(runtime.GOOS).state }
	installMachine   = installMachineSentinel
	joinConfirmInput = func(cmd *cobra.Command) (io.Reader, bool) {
		f, ok := cmd.InOrStdin().(*os.File)
		return cmd.InOrStdin(), ok && term.IsTerminal(int(f.Fd()))
	}
)

func newPairJoinCmd() *cobra.Command {
	var (
		name string
		yes  bool
	)
	c := &cobra.Command{
		Use:   "join <link>",
		Short: "Join with a ticket's link, and wait for a principal to approve",
		Long: "It makes this device's key if it has none, sends the public key with the ticket, checks " +
			"that the hub that answered holds the key the link names, and shows a code. Compare it with " +
			"the code the principal sees: the same code means the same key.\n\n" +
			"A machine's link (from `pair new --machine`) runs as root: it says what the machine accepts " +
			"and asks first, unless --yes. Once approved, it installs the sentinel as a service.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			link, err := pair.ParseLink(args[0])
			if err != nil {
				return err
			}
			if link.Machine {
				return joinMachine(cmd, link, yes)
			}
			stateDir, state, err := deviceState()
			if err != nil {
				return err
			}
			a, err := redeemLink(cmd, link, stateDir, name, deviceName(state), auth.Principal)
			if err != nil {
				return err
			}
			cmd.Printf("Asked %s to trust this device as %s.\n\n  Code: %s\n\n"+
				"Check that the principal sees the same code, then wait here.\n", link.Hub, a.Name, a.Code)
			if err := waitApproved(cmd.Context(), stateDir, link.Hub, a); err != nil {
				return err
			}
			cmd.Println("Approved. Waiting for the hub to take the new trust…")
			if err := waitTrusted(cmd.Context(), link.Hub); err != nil {
				return err
			}
			cmd.Printf("This device is trusted by %s. Reach it with --hub %s.\n", link.Hub, link.Hub)
			return nil
		},
	}
	c.Flags().StringVar(&name, "name", "", "the name to be trusted under when the ticket names none; this computer's without it")
	c.Flags().BoolVar(&yes, "yes", false, "for a machine's link: accept without asking")
	return c
}

// redeemLink spends the link's ticket on the key in stateDir and checks the
// hub's answer.
func redeemLink(cmd *cobra.Command, link pair.Link, stateDir, name, own string, role auth.Role) (pairAnswer, error) {
	line, err := device.PublicKey(stateDir)
	if err != nil {
		return pairAnswer{}, err
	}
	var a pairAnswer
	if err := plainJSON(cmd.Context(), link.Hub, http.MethodPost, serve.PairPrefix+"requests",
		map[string]any{"ticket": link.Ticket, "name": name, "device_name": own, "key": line}, &a); err != nil {
		return pairAnswer{}, err
	}
	if err := checkPairAnswer(link, line, a); err != nil {
		return pairAnswer{}, err
	}
	if a.Role != role {
		return pairAnswer{}, fmt.Errorf("the hub took the ticket for a %s, not a %s: do not go on", a.Role, role)
	}
	a.Code = pair.Code(link.Secret, line, a.Role, a.Name)
	return a, nil
}

func waitApproved(ctx context.Context, stateDir, hubURL string, a pairAnswer) error {
	signer, err := device.Key(stateDir)
	if err != nil {
		return err
	}
	hubKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(a.HubKey))
	if err != nil {
		return err
	}
	state, err := waitPairState(ctx, signer, hubKey, hubURL, a.ID, a.Expires)
	if err != nil {
		return err
	}
	if state != pair.Approved {
		return fmt.Errorf("the request was %s", state)
	}
	return nil
}

// joinMachine enrolls this machine: its sentinel's key goes with the ticket,
// and once a principal approves, the sentinel runs as a service.
func joinMachine(cmd *cobra.Command, link pair.Link, yes bool) error {
	if geteuid() != 0 {
		return errors.New("a machine joins as root, to run its sentinel as a service: run it again with sudo")
	}
	if err := checkHubURL(link.Hub); err != nil {
		return err
	}
	in, tty := joinConfirmInput(cmd)
	if !yes && !tty {
		return errors.New("nobody can answer here: run it in a terminal, or pass --yes to accept")
	}
	stateDir := machineStateDir()
	if err := rootOnlyDir(stateDir); err != nil {
		return err
	}
	// The ticket is spent before the question: the link sits in this
	// process's arguments, where another account on this machine can read it.
	a, err := redeemLink(cmd, link, stateDir, "", "", auth.Sentinel)
	if err != nil {
		return err
	}
	cmd.Printf("This enrolls this machine in the devmachine network of the hub at %s, as %s.\n"+
		"Once a principal approves it, this machine runs the devmachine sentinel as a root service.\n"+
		"Anyone that hub trusts as a principal can then run commands on this machine as root.\n"+
		"Undo it with `sudo devmachine sentinel uninstall`.\n\n", link.Hub, a.Name)
	if !yes {
		ok, err := confirm(in, cmd.OutOrStdout(), "Enroll this machine?")
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("not enrolled: the request is left unanswered, and expires")
		}
	}
	cmd.Printf("\n  Code: %s\n\nCheck that the principal sees the same code, then wait here.\n", a.Code)
	if err := waitApproved(cmd.Context(), stateDir, link.Hub, a); err != nil {
		return err
	}
	state, err := device.Load(stateDir)
	if err != nil {
		return err
	}
	state.Name = a.Name
	if err := device.Save(stateDir, state); err != nil {
		return fmt.Errorf("naming the sentinel: %w", err)
	}
	hubKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(a.HubKey))
	if err != nil {
		return err
	}
	if err := installMachine(cmd.Context(), hubTarget{URL: link.Hub, Key: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hubKey)))}); err != nil {
		return err
	}
	cmd.Printf("Approved. The sentinel of %s runs as a service, and connects once %s has the new trust.\n", a.Name, link.Hub)
	return nil
}

// installMachineSentinel puts this binary where the service runs it and
// installs the root sentinel's service for the hub.
func installMachineSentinel(ctx context.Context, hub hubTarget) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("finding this binary: %w", err)
	}
	script, err := installScript(runtime.GOOS, []hubTarget{hub}, nil)
	if err != nil {
		return err
	}
	dir, q := filepath.Dir(sentinelBinary), sentinelQuote
	if err := rootOwnedParents(dir); err != nil {
		return err
	}
	place := "set -e\n[ ! -L " + q(dir) + " ] || { echo " + q(dir+" is a link") + " >&2; exit 1; }\n" +
		"install -d -o root -g 0 -m 0755 " + q(dir) + "\n" +
		"if [ " + q(self) + " != " + q(sentinelBinary) + " ]; then install -o root -g 0 -m 0755 " +
		q(self) + " " + q(sentinelBinary+".new") + " && mv -f " + q(sentinelBinary+".new") + " " + q(sentinelBinary) + "; fi\n"
	if _, err := remote.Local().Run(ctx, place+script); err != nil {
		return fmt.Errorf("installing the sentinel service: %w", err)
	}
	return nil
}

// checkPairAnswer makes sure the hub that answered holds the key the link
// names, and took this device's own key for that ticket.
func checkPairAnswer(link pair.Link, line string, a pairAnswer) error {
	hubKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(a.HubKey))
	if err != nil || ssh.FingerprintSHA256(hubKey) != link.HubKey {
		return errors.New("the hub that answered does not hold the key the link names: do not go on")
	}
	mine := fingerprintOf(line)
	if a.Fingerprint != mine {
		return errors.New("the hub answered for another key: do not go on")
	}
	if err := auth.VerifyBytes(hubKey, pair.AnswerBytes(a.ID, mine, pair.Hash(link.Ticket), a.Role, a.Name), a.Signature); err != nil {
		return errors.New("the hub's answer is not signed by the key the link names: do not go on")
	}
	return nil
}

func waitPairState(ctx context.Context, signer ssh.Signer, hubKey ssh.PublicKey, hubURL, id string, expires time.Time) (string, error) {
	for {
		var st struct {
			State     string `json:"state"`
			Signature string `json:"signature"`
		}
		err := signedJSONWith(ctx, signer, hubURL, http.MethodGet, serve.PairPrefix+"requests/"+url.PathEscape(id)+"/state", nil, &st)
		if err == nil && auth.VerifyBytes(hubKey, pair.StateBytes(id, st.State), st.Signature) != nil {
			return "", errors.New("the hub's answer is not signed by the key the link names: do not go on")
		}
		if err == nil && st.State != pair.Pending {
			return st.State, nil
		}
		if time.Now().After(expires) {
			return pair.Expired, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(pairPoll):
		}
	}
}

// waitTrusted waits until the hub answers a call only a trusted principal's
// own signed request opens.
func waitTrusted(ctx context.Context, hubURL string) error {
	deadline := time.Now().Add(pairTrustWait)
	for {
		if signedJSON(ctx, hubURL, http.MethodGet, serve.PairPrefix+"devices", nil, nil) == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("approved, but the hub does not trust this device yet: " +
				"the principal's change may not have reached it. Try `devmachine hub status` in a minute")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pairPoll):
		}
	}
}

func newPairPendingCmd(opts *options) *cobra.Command {
	var hubURL string
	c := &cobra.Command{
		Use:   "pending",
		Short: "The devices waiting for approval",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			reqs, err := pendingRequests(cmd.Context(), opts, hubURL)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]any{"requests": reqs})
			}
			if len(reqs) == 0 {
				cmd.Println("No device is waiting.")
				return nil
			}
			for _, r := range reqs {
				cmd.Printf("%s  %-24s %-10s %s\n", r.ID, r.Name, r.Role, r.Fingerprint)
			}
			return nil
		},
	}
	c.Flags().StringVar(&hubURL, "hub", "", "the hub's URL; the first in hub.yml without it")
	return c
}

func pendingRequests(ctx context.Context, opts *options, hubURL string) ([]pair.Request, error) {
	h, err := pairHub(opts, hubURL)
	if err != nil {
		return nil, err
	}
	var out struct {
		Requests []pair.Request `json:"requests"`
	}
	if err := signedJSON(ctx, h.Address, http.MethodGet, serve.PairPrefix+"requests", nil, &out); err != nil {
		return nil, err
	}
	return out.Requests, nil
}

func newPairApproveCmd(opts *options) *cobra.Command {
	var (
		hubURL string
		code   string
	)
	c := &cobra.Command{
		Use:   "approve <id>",
		Short: "Trust a waiting device, once its code matches",
		Long: "--code is the code the new device shows. This device makes the code it expects from the " +
			"secret its `pair new` kept and the key the request carries, so nobody is approved without " +
			"both screens agreeing, and only on the device that made the ticket. The hub records the " +
			"approval first; then the trust is written here, as `auth add` writes it, and pushed.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reqs, err := pendingRequests(cmd.Context(), opts, hubURL)
			if err != nil {
				return err
			}
			var req *pair.Request
			for i := range reqs {
				if reqs[i].ID == args[0] {
					req = &reqs[i]
				}
			}
			if req == nil {
				return fmt.Errorf("no waiting request %s: `devmachine pair pending` lists them", args[0])
			}
			if fingerprintOf(req.Key) != req.Fingerprint {
				return errors.New("the hub's request does not match its own key: do not approve it")
			}
			made, ok, err := pairTicketFor(req.Ticket)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("this device did not make the ticket request %s came with: approve it on the device that ran `pair new`", req.ID)
			}
			if made.Role != req.Role || (made.Name != "" && made.Name != req.Name) {
				return fmt.Errorf("the hub's request is for a %s named %s, not the ticket this device made: do not approve it", req.Role, req.Name)
			}
			if strings.ReplaceAll(code, " ", "") != strings.ReplaceAll(pair.Code(made.Secret, req.Key, req.Role, req.Name), " ", "") {
				return errors.New("the code does not match what the new device's key makes: do not approve it, and make a new ticket")
			}
			if f, err := trustedDevices(cmd, opts); err != nil {
				return err
			} else if _, taken := f.Named(req.Name); taken {
				return fmt.Errorf("a device named %s is already trusted: deny this request, or revoke %s first", req.Name, req.Name)
			}
			h, err := pairHub(opts, hubURL)
			if err != nil {
				return err
			}
			if err := signedJSON(cmd.Context(), h.Address, http.MethodPost,
				serve.PairPrefix+"requests/"+url.PathEscape(req.ID)+"/approve", map[string]any{}, nil); err != nil {
				return err
			}
			if err := trustPaired(cmd, opts, *req); err != nil {
				return fmt.Errorf("the hub has the approval, but trusting the device failed, so it stays out: %w", err)
			}
			forgetPairTicket(req.Ticket)
			cmd.Printf("Approved %s as a %s. It is in once the hub has the change.\n", req.Name, req.Role)
			return nil
		},
	}
	c.Flags().StringVar(&hubURL, "hub", "", "the hub's URL; the first in hub.yml without it")
	c.Flags().StringVar(&code, "code", "", "the code the new device shows")
	_ = c.MarkFlagRequired("code")
	return c
}

// trustPaired writes the new device's trust: an entry in the registry when
// this device pinned one, auth.yml committed and pushed otherwise.
func trustPaired(cmd *cobra.Command, opts *options, req pair.Request) error {
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return err
	}
	if err := refuseDelegateKey(dir, req.Key); err != nil {
		return err
	}
	if req.Role == auth.Sentinel {
		return trustPairedMachine(cmd, opts, req)
	}
	r, err := openRegistry(opts, cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	if r != nil {
		return r.write(cmd.Context(), trust.OpAdd, &trust.Device{Name: req.Name, Role: req.Role, Key: req.Key})
	}
	if err := trustDevice(cmd, opts, auth.Device{Name: req.Name, Role: req.Role, Key: req.Key, Added: now().UTC()}); err != nil {
		return err
	}
	pushConfig(cmd, opts)
	return nil
}

// trustPairedMachine trusts a machine's sentinel as `sentinel deploy` does,
// but never in place of a sentinel already trusted under that name.
func trustPairedMachine(cmd *cobra.Command, opts *options, req pair.Request) error {
	f, err := trustedDevices(cmd, opts)
	if err != nil {
		return err
	}
	if _, taken := f.Named(req.Name); taken {
		return fmt.Errorf("%s already has a trusted sentinel: `devmachine pair revoke %s` first to enroll it again", req.Name, req.Name)
	}
	entry := &trust.Device{Name: req.Name, Role: auth.Sentinel, Machine: req.Name, Key: req.Key}
	r, err := openRegistry(opts, cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	if r != nil {
		return r.write(cmd.Context(), trust.OpAdd, entry)
	}
	if err := trustDevice(cmd, opts, auth.Device{Name: req.Name, Role: auth.Sentinel, Key: req.Key, Added: now().UTC()}); err != nil {
		return err
	}
	pushConfig(cmd, opts)
	return nil
}

// rootOnlyDir makes dir, or checks the one there, as a folder only this
// account owns and reads: root writes a key into it, so a folder another
// account can write, or a link, would let that account choose the key.
func rootOnlyDir(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("making the sentinel's state: %w", err)
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return fmt.Errorf("reading the sentinel's state: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder: move it away first", dir)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Geteuid() {
		return fmt.Errorf("%s belongs to another account: remove it, or give it to root", dir)
	}
	return os.Chmod(dir, 0o700)
}

// rootOwnedParents refuses dir, or a folder above it, that another account
// owns or can write: that account could put its own binary where the root
// service runs it. Folders not made yet are checked from the first that is,
// with links followed.
func rootOwnedParents(dir string) error {
	p := filepath.Clean(dir)
	for {
		if _, err := os.Lstat(p); err == nil || p == filepath.Dir(p) {
			break
		}
		p = filepath.Dir(p)
	}
	p, err := filepath.EvalSymlinks(p)
	if err != nil {
		return fmt.Errorf("checking %s: %w", dir, err)
	}
	for ; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil {
			return fmt.Errorf("checking %s: %w", p, err)
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if ok && st.Uid != 0 {
			return fmt.Errorf("%s belongs to another account, which could replace the binary root runs: give it to root first", p)
		}
		if info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0 {
			return fmt.Errorf("%s can be written by other accounts, which could replace the binary root runs: chmod go-w it first", p)
		}
		if p == filepath.Dir(p) {
			return nil
		}
	}
}

// pushConfig pushes the configuration when it has a remote, so the hubs
// pull the change; without one, it says how the change gets there.
func pushConfig(cmd *cobra.Command, opts *options) {
	dir, _, err := config.Dir(opts.configDir)
	if err != nil || !repo.IsRepo(dir) {
		return
	}
	if err := repo.Push(cmd.Context(), dir); err != nil {
		cmd.PrintErrf("The change is committed but not pushed (%v): push it so the hubs see it.\n", err)
	}
}

func newPairDenyCmd(opts *options) *cobra.Command {
	var hubURL string
	c := &cobra.Command{
		Use:   "deny <id>",
		Short: "Refuse a waiting device",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			h, err := pairHub(opts, hubURL)
			if err != nil {
				return err
			}
			if err := signedJSON(cmd.Context(), h.Address, http.MethodPost,
				serve.PairPrefix+"requests/"+url.PathEscape(args[0])+"/deny", map[string]any{}, nil); err != nil {
				return err
			}
			cmd.Println("Refused.")
			return nil
		},
	}
	c.Flags().StringVar(&hubURL, "hub", "", "the hub's URL; the first in hub.yml without it")
	return c
}

type pairDeviceRow struct {
	Name        string     `json:"name"`
	Role        auth.Role  `json:"role"`
	Fingerprint string     `json:"fingerprint"`
	Added       time.Time  `json:"added"`
	LastSeen    *time.Time `json:"last_seen,omitempty"`
}

func newPairDevicesCmd(opts *options) *cobra.Command {
	var hubURL string
	c := &cobra.Command{
		Use:   "devices",
		Short: "The trusted devices, with when each was last seen by the hub",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := trustedDevices(cmd, opts)
			if err != nil {
				return err
			}
			var seen struct {
				LastSeen map[string]time.Time `json:"last_seen"`
			}
			if h, err := pairHub(opts, hubURL); err == nil {
				if err := signedJSON(cmd.Context(), h.Address, http.MethodGet, serve.PairPrefix+"devices", nil, &seen); err != nil {
					cmd.PrintErrf("Without last use: %v\n", err)
				}
			}
			rows := make([]pairDeviceRow, 0, len(f.Devices))
			for _, d := range f.Devices {
				fp, _ := d.Fingerprint()
				row := pairDeviceRow{Name: d.Name, Role: d.Role, Fingerprint: fp, Added: d.Added}
				if t, ok := seen.LastSeen[fp]; ok {
					row.LastSeen = &t
				}
				rows = append(rows, row)
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]any{"devices": rows})
			}
			for _, r := range rows {
				last := "-"
				if r.LastSeen != nil {
					last = r.LastSeen.Local().Format("2006-01-02 15:04")
				}
				cmd.Printf("%-24s %-10s %-17s %s\n", r.Name, r.Role, last, r.Fingerprint)
			}
			return nil
		},
	}
	c.Flags().StringVar(&hubURL, "hub", "", "the hub's URL; the first in hub.yml without it")
	return c
}

func newPairRevokeCmd(opts *options) *cobra.Command {
	var hubURL string
	c := &cobra.Command{
		Use:   "revoke <name>",
		Short: "Stop trusting a device, and cut it off now",
		Long: "It removes the device's trust, as `auth rm` does, and tells every hub in hub.yml (or the " +
			"one --hub names) to refuse its key at once and end what it has open, without waiting for " +
			"the change to reach them.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := trustedDevices(cmd, opts)
			if err != nil {
				return err
			}
			var fp string
			for _, d := range f.Devices {
				if d.Name == args[0] {
					fp, _ = d.Fingerprint()
				}
			}
			if fp == "" {
				return fmt.Errorf("no device named %s is trusted", args[0])
			}
			hubs, err := hubsForPairing(opts, hubURL)
			if err != nil {
				return err
			}
			var failed []error
			for _, h := range hubs {
				if err := signedJSON(cmd.Context(), h.Address, http.MethodPost, serve.PairPrefix+"revoke",
					map[string]any{"fingerprint": fp}, nil); err != nil {
					failed = append(failed, fmt.Errorf("%s: %w", h.Name, err))
				}
			}
			if err := untrustNamed(cmd, opts, args[0]); err != nil {
				return err
			}
			if len(failed) > 0 {
				return fmt.Errorf("%s is no longer trusted, but not every hub cut it off now: %w", args[0], errors.Join(failed...))
			}
			names := make([]string, 0, len(hubs))
			for _, h := range hubs {
				names = append(names, h.Name)
			}
			cmd.Printf("%s is no longer trusted, and %s refused it at once.\n", args[0], strings.Join(names, ", "))
			return nil
		},
	}
	c.Flags().StringVar(&hubURL, "hub", "", "the hub's URL; every hub in hub.yml without it")
	return c
}

func untrustNamed(cmd *cobra.Command, opts *options, name string) error {
	r, err := openRegistry(opts, cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	if r != nil {
		return r.write(cmd.Context(), trust.OpRemove, &trust.Device{Name: name})
	}
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return err
	}
	f, err := auth.Read(dir)
	if err != nil {
		return err
	}
	if !f.Remove(name) {
		return fmt.Errorf("no device named %s is trusted", name)
	}
	if err := auth.Write(dir, f); err != nil {
		return err
	}
	repo.AutoCommit(cmd.Context(), dir, "chore(config): stop trusting device "+name)
	pushConfig(cmd, opts)
	return nil
}

// pairHub is the hub --hub names, with its key from hub.yml, or the first
// hub in hub.yml.
func pairHub(opts *options, hubURL string) (hubEntry, error) {
	hubs, err := hubsForPairing(opts, hubURL)
	if err != nil {
		return hubEntry{}, err
	}
	return hubs[0], nil
}

func hubsForPairing(opts *options, hubURL string) ([]hubEntry, error) {
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return nil, err
	}
	f, err := readHubs(dir)
	if err != nil {
		return nil, err
	}
	if hubURL == "" {
		if len(f.Hubs) == 0 {
			return nil, errors.New("no hub in " + hubFileName + ": give --hub")
		}
		return f.Hubs, nil
	}
	for _, h := range f.Hubs {
		if strings.TrimRight(h.Address, "/") == strings.TrimRight(hubURL, "/") {
			return []hubEntry{h}, nil
		}
	}
	return nil, fmt.Errorf("%s is not a hub in %s, which holds the hub's key a link must carry", hubURL, hubFileName)
}

// signedJSON sends a request signed with this device's key, the body as
// JSON, and reads the JSON answer into out.
func signedJSON(ctx context.Context, hubURL, method, path string, in, out any) error {
	stateDir, err := device.Dir()
	if err != nil {
		return err
	}
	signer, err := device.Key(stateDir)
	if err != nil {
		return err
	}
	return signedJSONWith(ctx, signer, hubURL, method, path, in, out)
}

// signedJSONWith is signedJSON with another key than this device's.
func signedJSONWith(ctx context.Context, signer ssh.Signer, hubURL, method, path string, in, out any) error {
	var body []byte
	var err error
	if in != nil {
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(hubURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("building the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if err := auth.Sign(req, signer, body, now()); err != nil {
		return err
	}
	resp, err := pairClient.Do(req)
	if err != nil {
		return fmt.Errorf("calling the hub: %w", err)
	}
	return decodeAnswer(resp, out)
}

// plainJSON is signedJSON without a signature, for a device with no trust.
func plainJSON(ctx context.Context, hubURL, method, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(hubURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("building the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := pairClient.Do(req)
	if err != nil {
		return fmt.Errorf("calling the hub: %w", err)
	}
	return decodeAnswer(resp, out)
}

func decodeAnswer(resp *http.Response, out any) error {
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("reading the hub's answer: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error struct {
				Kind    string `json:"kind"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
			return fmt.Errorf("the hub answered %s: %s", resp.Status, e.Error.Message)
		}
		return fmt.Errorf("the hub answered %s", resp.Status)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("reading the hub's answer: %w", err)
	}
	return nil
}

// pairTicket is what a principal keeps of a ticket it made: the link's
// secret, which never reaches the hub, and what the ticket was for.
type pairTicket struct {
	Secret  string    `json:"secret"`
	Role    auth.Role `json:"role"`
	Name    string    `json:"name,omitempty"`
	Expires time.Time `json:"expires"`
}

func pairTicketsPath() (string, error) {
	dir, err := device.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pair-tickets.json"), nil
}

func readPairTickets() (map[string]pairTicket, string, error) {
	path, err := pairTicketsPath()
	if err != nil {
		return nil, "", err
	}
	out := map[string]pairTicket{}
	body, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, "", fmt.Errorf("reading the tickets this device made: %w", err)
	default:
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, "", fmt.Errorf("reading %s: %w", path, err)
		}
	}
	for k, t := range out {
		if now().After(t.Expires.Add(time.Hour)) {
			delete(out, k)
		}
	}
	return out, path, nil
}

func writePairTickets(path string, all map[string]pairTicket) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	body, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pair-tickets-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(body, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func keepPairTicket(hash string, t pairTicket) error {
	all, path, err := readPairTickets()
	if err != nil {
		return err
	}
	all[hash] = t
	if err := writePairTickets(path, all); err != nil {
		return fmt.Errorf("keeping the ticket's secret: %w", err)
	}
	return nil
}

func pairTicketFor(hash string) (pairTicket, bool, error) {
	all, _, err := readPairTickets()
	if err != nil {
		return pairTicket{}, false, err
	}
	t, ok := all[hash]
	return t, ok, nil
}

func forgetPairTicket(hash string) {
	all, path, err := readPairTickets()
	if err != nil {
		return
	}
	delete(all, hash)
	_ = writePairTickets(path, all)
}
