package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
	"golang.org/x/term"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/doctor"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/mydevmachine/devmachine/internal/serve"
	"github.com/mydevmachine/devmachine/internal/trust"
)

// anchorFileName holds the registry's anchor in the device's state
// directory. It is a file of its own, not a field of device.yml, so a CLI
// from before the registry, rewriting device.yml, cannot drop it.
const anchorFileName = "trust-anchor"

var validAnchor = regexp.MustCompile(`^[0-9a-f]{64}$`)

// readAnchor is the anchor this device pinned; empty while the registry is
// off for it.
func readAnchor(stateDir string) (string, error) {
	body, err := os.ReadFile(filepath.Join(stateDir, anchorFileName))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	anchor := strings.TrimSpace(string(body))
	if !validAnchor.MatchString(anchor) {
		return "", fmt.Errorf("%s does not hold an anchor", filepath.Join(stateDir, anchorFileName))
	}
	return anchor, nil
}

func pinAnchor(stateDir, anchor string) error {
	if !validAnchor.MatchString(anchor) {
		return fmt.Errorf("%q is not an anchor: it is 64 hexadecimal characters", anchor)
	}
	pinned, err := readAnchor(stateDir)
	if err != nil {
		return err
	}
	if pinned != "" && pinned != anchor {
		return fmt.Errorf("this device already trusts the registry anchored at %s", pinned)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stateDir, anchorFileName), []byte(anchor+"\n"), 0o600)
}

// registry is this device's side of the trust registry: the anchor it
// pinned, its verified copy of the log, its key and the hubs to talk to.
type registry struct {
	anchor string
	store  *trust.Store
	signer ssh.Signer
	name   string
	hubs   []hubEntry
	out    io.Writer
}

// openRegistry returns nil, nil when this device has pinned no anchor.
func openRegistry(opts *options, out io.Writer) (*registry, error) {
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return nil, err
	}
	return openRegistryIn(dir, out)
}

// openRegistryIn is openRegistry for a configuration directory already
// found.
func openRegistryIn(dir string, out io.Writer) (*registry, error) {
	stateDir, err := device.Dir()
	if err != nil {
		return nil, err
	}
	anchor, err := readAnchor(stateDir)
	if err != nil || anchor == "" {
		return nil, err
	}
	_, state, err := deviceState()
	if err != nil {
		return nil, err
	}
	store, err := trust.Open(stateDir, anchor)
	if err != nil {
		return nil, err
	}
	signer, err := device.Key(stateDir)
	if err != nil {
		return nil, err
	}
	f, err := readHubs(dir)
	if err != nil {
		return nil, err
	}
	return &registry{anchor: anchor, store: store, signer: signer, name: deviceName(state), hubs: f.Hubs, out: out}, nil
}

// refresh reads every hub's log into this device's copy. A log that parted
// from this device's copy is merged by the fork rule every hub applies, so a
// device whose own entry lost a fork follows the network instead of
// refusing every hub; a log that is not valid from the anchor, or a fork
// both of whose branches remove a device, is named and ignored. Entries of
// this device's own that a merge dropped are signed again on the new head.
func (r *registry) refresh(ctx context.Context) {
	defer r.reportOrphans()
	for _, h := range r.hubs {
		theirs, err := fetchLog(ctx, h.Address, r.signer)
		if err != nil {
			fmt.Fprintf(r.out, "%s: %v\n", h.Name, err)
			continue
		}
		if theirs.Anchor != r.anchor {
			fmt.Fprintf(r.out, "%s: anchored at %s, not this network's %s; ignored\n", h.Name, theirs.Anchor, r.anchor)
			continue
		}
		if ok, _ := trust.Extends(r.store.Log(), theirs.Entries); !ok {
			if behind, _ := trust.Extends(theirs.Entries, r.store.Log()); behind {
				continue
			}
		}
		if _, err := r.store.Adopt(theirs.Entries); err != nil {
			if errors.Is(err, trust.ErrFork) {
				fmt.Fprintf(r.out, "%s: %v; run `devmachine auth registry resolve` on a principal\n", h.Name, err)
				continue
			}
			fmt.Fprintf(r.out, "%s: its log cannot be merged with this device's (%v); ignored\n", h.Name, err)
		}
	}
}

// push sends every hub the entries it is missing from this device's copy.
func (r *registry) push(ctx context.Context) (reached int) {
	log := r.store.Log()
	for _, h := range r.hubs {
		head, err := fetchHead(ctx, h.Address)
		if err != nil {
			fmt.Fprintf(r.out, "%s: %v\n", h.Name, err)
			continue
		}
		if head.Anchor != r.anchor {
			fmt.Fprintf(r.out, "%s: anchored at %q, not %s: deploy it again with `devmachine hub deploy`\n", h.Name, head.Anchor, r.anchor)
			continue
		}
		ok := true
		for _, e := range log {
			if e.Seq < head.Next {
				continue
			}
			if err := postEntry(ctx, h.Address, e); err != nil {
				fmt.Fprintf(r.out, "%s: entry %d: %v\n", h.Name, e.Seq, err)
				ok = false
				break
			}
		}
		if ok {
			reached++
		}
	}
	return reached
}

// reportOrphans names each entry of this device's own that a merge dropped
// and says what to run to sign it again on the new head. It never signs by
// itself: the winning branch may have removed that device on purpose.
func (r *registry) reportOrphans() {
	mine := ssh.FingerprintSHA256(r.signer.PublicKey())
	state, err := r.store.State()
	if err != nil {
		return
	}
	for _, e := range r.store.Orphans() {
		if e.By != mine || e.Device == nil || (e.Op != trust.OpAdd && e.Op != trust.OpRemove) {
			continue
		}
		d, in := state.Named(e.Device.Name)
		if (e.Op == trust.OpAdd && in && d.Key == e.Device.Key) || (e.Op == trust.OpRemove && !in) {
			continue
		}
		if e.Op == trust.OpRemove && d.Since >= e.Seq {
			// The device was added again after the dropped removal, perhaps
			// under a new key: removing it now is a new decision.
			fmt.Fprintf(r.out, "Your entry %d (remove %s) lost a fork; %s was added again since, so check it before removing it.\n", e.Seq, e.Device.Name, e.Device.Name)
			continue
		}
		if e.Op == trust.OpAdd && removedSince(r.store.Log(), e.Device.Name, e.Seq) {
			// The winning branch removed that name on purpose: not suggested back.
			fmt.Fprintf(r.out, "Your entry %d (add %s) lost a fork to a branch that removed %s.\n", e.Seq, e.Device.Name, e.Device.Name)
			continue
		}
		again := "devmachine auth rm " + e.Device.Name
		if e.Op == trust.OpAdd {
			again = "devmachine auth add " + e.Device.Name + " --key '" + e.Device.Key + "'"
			if e.Device.Role != auth.Principal {
				again = "devmachine sentinel deploy " + e.Device.Machine
			}
		}
		fmt.Fprintf(r.out, "Your entry %d (%s %s) lost a fork to another principal's and is not in the registry. If you still want it, run: %s\n",
			e.Seq, e.Op, e.Device.Name, again)
	}
}

// removedSince says whether log removes the device name at or after seq.
func removedSince(log []trust.Entry, name string, seq int) bool {
	for _, e := range log {
		if e.Seq >= seq && e.Op == trust.OpRemove && e.Device != nil && e.Device.Name == name {
			return true
		}
	}
	return false
}

// write signs one entry on the newest log the hubs give, keeps it and sends
// it to them.
func (r *registry) write(ctx context.Context, op trust.Op, d *trust.Device) error {
	r.refresh(ctx)
	state, err := r.store.State()
	if err != nil {
		return err
	}
	e, err := state.Write(op, d, "", r.signer, now())
	if err != nil {
		return err
	}
	// The entry is kept here only once a hub has taken it: one every hub
	// refused would otherwise sit at the end of this device's log and make
	// every hub look behind.
	r.push(ctx)
	taken := 0
	for _, h := range r.hubs {
		if err := postEntry(ctx, h.Address, e); err != nil {
			fmt.Fprintf(r.out, "%s: %v\n", h.Name, err)
			continue
		}
		taken++
	}
	if taken == 0 {
		return errors.New("no hub took the entry, so nothing changed")
	}
	return r.store.Append(e)
}

func fetchHead(ctx context.Context, address string) (serve.HeadAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(address, "/")+serve.TrustHeadPath, nil)
	if err != nil {
		return serve.HeadAnswer{}, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return serve.HeadAnswer{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized {
		return serve.HeadAnswer{}, errors.New("it keeps no trust registry: deploy it again with `devmachine hub deploy`")
	}
	if resp.StatusCode != http.StatusOK {
		return serve.HeadAnswer{}, fmt.Errorf("answered %s", resp.Status)
	}
	var h serve.HeadAnswer
	return h, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&h)
}

func postEntry(ctx context.Context, address string, e trust.Entry) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, err := json.Marshal(e)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(address, "/")+serve.TrustPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusCreated {
		return nil
	}
	// A hub answers {"error": {"kind", "message"}}, as every other route.
	var p struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&p)
	if p.Error.Message == "" {
		return fmt.Errorf("answered %s", resp.Status)
	}
	return fmt.Errorf("answered %s: %s", resp.Status, p.Error.Message)
}

func newAuthRegistryCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:    "registry",
		Short:  "The trust registry: trust kept in a signed log on the hubs, not in git",
		Hidden: true,
	}
	c.AddCommand(newAuthRegistryInitCmd(opts), newAuthRegistryPushCmd(opts), newAuthRegistryStatusCmd(opts), newAuthRegistryRecoverCmd(opts),
		newAuthRegistryResolveCmd(opts))
	return c
}

func newAuthRegistryInitCmd(opts *options) *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use:   "init",
		Short: "Start the trust registry from " + auth.FileName + ", with this device as its first principal",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			stateDir, state, err := deviceState()
			if err != nil {
				return err
			}
			if pinned, err := readAnchor(stateDir); err != nil || pinned != "" {
				if err != nil {
					return err
				}
				return fmt.Errorf("this device already trusts the registry anchored at %s", pinned)
			}
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			file, err := auth.Read(dir)
			if err != nil {
				return err
			}
			signer, err := device.Key(stateDir)
			if err != nil {
				return err
			}
			self := ssh.FingerprintSHA256(signer.PublicKey())
			name := deviceName(state)
			var carried []trust.Device
			cmd.Printf("The registry will trust %s (this device) as its first principal, and from %s:\n", name, auth.FileName)
			for _, d := range file.Devices {
				fp, err := d.Fingerprint()
				if err != nil || fp == self {
					continue
				}
				pub, _ := d.PublicKey()
				if pub.Type() != ssh.KeyAlgoED25519 {
					cmd.Printf("  %-24s %-10s skipped: a %s key; the registry takes ed25519 keys only\n", d.Name, d.Role, pub.Type())
					continue
				}
				td := trust.Device{Name: d.Name, Role: d.Role, Key: strings.TrimSpace(d.Key)}
				if d.Role == auth.Sentinel {
					td.Machine, td.Workspace = d.MachineName(), d.Workspace
				}
				carried = append(carried, td)
				cmd.Printf("  %-24s %-10s %s\n", d.Name, d.Role, fp)
			}
			if !yes {
				ok, err := confirm(cmd.InOrStdin(), cmd.OutOrStdout(), "Start the registry with these devices?")
				if err != nil {
					return err
				}
				if !ok {
					return errDeclined
				}
			}
			recovery, line, err := trust.NewRecovery()
			if err != nil {
				return err
			}
			first := trust.Device{Name: name, Role: auth.Principal, Key: trust.PublicLine(signer.PublicKey())}
			genesis, anchor, err := trust.Genesis(first, signer, recovery, now())
			if err != nil {
				return err
			}
			store, err := trust.Open(stateDir, anchor)
			if err != nil {
				return err
			}
			if err := store.Append(genesis); err != nil {
				return err
			}
			for _, d := range carried {
				state, err := store.State()
				if err != nil {
					return err
				}
				d := d
				e, err := state.Write(trust.OpAdd, &d, "", signer, now())
				if err != nil {
					return fmt.Errorf("%s: %w", d.Name, err)
				}
				if err := store.Append(e); err != nil {
					return err
				}
			}
			if err := pinAnchor(stateDir, anchor); err != nil {
				return err
			}
			cmd.Printf("\nThe recovery key. It is shown this once and kept nowhere: put it in a password manager or on paper.\n\n  %s\n\n", line)
			cmd.Printf("The registry's anchor: %s\n\n", anchor)
			cmd.Println("Next: `devmachine hub deploy <machine>` for each hub, which gives it the anchor, then `devmachine auth registry push`.")
			return nil
		},
	}
	c.Flags().BoolVar(&yes, "yes", false, "start without asking")
	return c
}

func newAuthRegistryPushCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "push",
		Short: "Send every hub the entries it is missing",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := openRegistry(opts, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			if r == nil {
				return errNoRegistry
			}
			reached := r.push(cmd.Context())
			cmd.Printf("%d of %d hubs hold this device's log.\n", reached, len(r.hubs))
			if reached < len(r.hubs) {
				return errors.New("some hubs did not take the log")
			}
			if reached > 0 {
				dir, _, err := config.Dir(opts.configDir)
				if err != nil {
					return err
				}
				if missing := notInRegistry(dir, r); len(missing) > 0 {
					cmd.Printf("%s is not frozen: %s trusts %s, which the registry does not. Add them with `devmachine auth add`, or remove them from %s.\n",
						auth.FileName, auth.FileName, strings.Join(missing, ", "), auth.FileName)
					return nil
				}
				frozen, err := auth.Freeze(dir)
				if err != nil {
					return err
				}
				if frozen {
					repo.AutoCommit(cmd.Context(), dir, "chore(config): freeze auth.yml, every hub trusts the registry")
					cmd.Printf("Every hub trusts the registry, so %s is frozen: it is kept for its history and no longer read.\n", auth.FileName)
				}
			}
			return nil
		},
	}
}

var errNoRegistry = errors.New("this device trusts no registry: `devmachine auth registry init` starts one")

type registryHub struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Next   int    `json:"next,omitempty"`
}

func newAuthRegistryStatusCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Where each hub's log stands against this device's",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := openRegistry(opts, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			if r == nil {
				return errNoRegistry
			}
			r.refresh(cmd.Context())
			mine := r.store.Log()
			rows := []registryHub{}
			for _, h := range r.hubs {
				row := registryHub{Name: h.Name}
				theirs, err := fetchLog(cmd.Context(), h.Address, r.signer)
				switch {
				case err != nil:
					row.Status = "unreachable"
				case theirs.Anchor != r.anchor:
					row.Status = "another anchor"
				default:
					row.Next = len(theirs.Entries)
					ahead, _ := trust.Extends(mine, theirs.Entries)
					behind, _ := trust.Extends(theirs.Entries, mine)
					switch {
					case ahead && behind:
						row.Status = "current"
					case behind:
						row.Status = "behind"
					case ahead:
						row.Status = "ahead"
					default:
						row.Status = "rewriting history"
						if _, _, err := trust.Merge(r.anchor, mine, theirs.Entries); errors.Is(err, trust.ErrFork) {
							row.Status = "forked: run `devmachine auth registry resolve`"
						} else if err == nil {
							row.Status = "forked: merges at its next exchange"
						}
					}
				}
				rows = append(rows, row)
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]any{"anchor": r.anchor, "entries": len(mine), "hubs": rows})
			}
			cmd.Printf("Anchor %s, %d entries here.\n", r.anchor, len(mine))
			for _, row := range rows {
				cmd.Printf("%-24s %s\n", row.Name, row.Status)
			}
			return nil
		},
	}
}

func newAuthRegistryRecoverCmd(opts *options) *cobra.Command {
	var (
		anchor string
		remove string
		rotate bool
	)
	c := &cobra.Command{
		Use:   "recover",
		Short: "Use the recovery key: trust this device, remove a lost one, or replace the key",
		Long: "It reads the recovery key line from the terminal (or stdin), signs one entry, sends it to " +
			"the hubs and forgets the key. Every hub and device shows the entry.\n\n" +
			"Without flags the entry trusts this device as a principal, for when no principal is at hand. " +
			"--remove <name> removes a device, a principal included: a lost or stolen laptop is removed " +
			"this way, since one principal cannot remove another. --rotate replaces the recovery key with " +
			"a new one, printed once: the old line stops working.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if remove != "" && rotate {
				return errors.New("give --remove or --rotate, not both")
			}
			stateDir, state, err := deviceState()
			if err != nil {
				return err
			}
			pinned, err := readAnchor(stateDir)
			if err != nil {
				return err
			}
			if anchor == "" {
				anchor = pinned
			}
			if !validAnchor.MatchString(anchor) {
				return fmt.Errorf("give the registry's anchor with --anchor: 64 hexadecimal characters")
			}
			if pinned != "" && pinned != anchor {
				return fmt.Errorf("this device already trusts the registry anchored at %s", pinned)
			}
			line, err := readRecoveryLine(cmd)
			if err != nil {
				return err
			}
			recovery, err := trust.ParseRecovery(line)
			if err != nil {
				return err
			}
			signer, err := device.Key(stateDir)
			if err != nil {
				return err
			}
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			f, err := readHubs(dir)
			if err != nil {
				return err
			}
			entry := trust.Entry{Op: trust.OpAdd, Device: &trust.Device{Name: deviceName(state), Role: auth.Principal, Key: trust.PublicLine(signer.PublicKey())}}
			var newLine string
			switch {
			case remove != "":
				entry = trust.Entry{Op: trust.OpRemove, Device: &trust.Device{Name: remove}}
			case rotate:
				next, l, err := trust.NewRecovery()
				if err != nil {
					return err
				}
				entry = trust.Entry{Op: trust.OpRotateRecovery, Recovery: trust.PublicLine(next.PublicKey())}
				newLine = l
				cmd.Printf("The new recovery key, shown only now. Write it down, away from every device; it "+
					"replaces the old one once a hub takes it:\n\n  %s\n\n", newLine)
			}
			took, err := sendRecoveryEntry(cmd, f.Hubs, anchor, recovery, entry)
			if err != nil && rotate {
				return fmt.Errorf("%w: the line above is not in use, keep the old one", err)
			}
			if err != nil {
				return err
			}
			theirs, err := fetchLogFrom(cmd.Context(), []hubEntry{took}, signer, anchor)
			if err != nil {
				return fmt.Errorf("%s took the entry, but its log could not be read back: %w", took.Name, err)
			}
			st, err := trust.Replay(anchor, theirs)
			if err != nil {
				return err
			}
			switch {
			case remove != "":
				if _, ok := st.Named(remove); ok {
					return fmt.Errorf("the hubs' log still trusts %s", remove)
				}
			case rotate:
				if st.Recovery != entry.Recovery {
					return fmt.Errorf("%s took the rotation, but its log does not hold the new recovery key: check `auth registry status` before using either line", took.Name)
				}
			default:
				if _, ok := st.Find(ssh.FingerprintSHA256(signer.PublicKey())); !ok {
					return errors.New("the hubs' log does not trust this device")
				}
			}
			store, err := trust.Open(stateDir, anchor)
			if err != nil {
				return err
			}
			if _, err := store.Adopt(theirs); err != nil {
				return err
			}
			if err := pinAnchor(stateDir, anchor); err != nil {
				return err
			}
			r := &registry{anchor: anchor, store: store, signer: signer, hubs: f.Hubs, out: cmd.ErrOrStderr()}
			r.push(cmd.Context())
			switch {
			case remove != "":
				cmd.Printf("%s is no longer trusted, by the recovery key. Every device will show it.\n", remove)
			case rotate:
				cmd.Println("The recovery key is replaced: the line above works, the old one no longer does.")
			default:
				cmd.Printf("%s is trusted as a principal, by the recovery key. Every device will show it.\n", entry.Device.Name)
			}
			return nil
		},
	}
	c.Flags().StringVar(&anchor, "anchor", "", "the registry's anchor, as `auth registry status` prints it on another device or as init printed it; defaults to the anchor this device pinned")
	c.Flags().StringVar(&remove, "remove", "", "remove this device instead, a principal included")
	c.Flags().BoolVar(&rotate, "rotate", false, "replace the recovery key with a new one instead")
	return c
}

// sendRecoveryEntry signs entry with the recovery key once, on the head of
// the first hub with this anchor, and sends that same entry until a hub
// takes it. Signing again for another hub could put two entries at one
// position when a hub took the first without answering.
func sendRecoveryEntry(cmd *cobra.Command, hubs []hubEntry, anchor string, recovery ssh.Signer, entry trust.Entry) (hubEntry, error) {
	var signed *trust.Entry
	for _, h := range hubs {
		head, err := fetchHead(cmd.Context(), h.Address)
		if err != nil || head.Anchor != anchor || head.Next == 0 {
			continue
		}
		if signed == nil {
			e := entry
			e.Seq, e.Prev, e.Time = head.Next, head.Head, now().UTC()
			if err := e.Sign(recovery); err != nil {
				return hubEntry{}, err
			}
			signed = &e
		}
		if head.Next != signed.Seq || head.Head != signed.Prev {
			continue
		}
		if err := postEntry(cmd.Context(), h.Address, *signed); err != nil {
			cmd.PrintErrf("%s: %v\n", h.Name, err)
			continue
		}
		return h, nil
	}
	return hubEntry{}, errors.New("no hub with this anchor took the entry")
}

func fetchLogFrom(ctx context.Context, hubs []hubEntry, signer ssh.Signer, anchor string) ([]trust.Entry, error) {
	var errs []error
	for _, h := range hubs {
		a, err := fetchLog(ctx, h.Address, signer)
		if err == nil && a.Anchor == anchor {
			return a.Entries, nil
		}
		if err == nil {
			err = errors.New("another anchor")
		}
		errs = append(errs, fmt.Errorf("%s: %w", h.Name, err))
	}
	return nil, errors.Join(errs...)
}

func readRecoveryLine(cmd *cobra.Command) (string, error) {
	if f, ok := cmd.InOrStdin().(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		cmd.PrintErr("recovery key: ")
		body, err := term.ReadPassword(int(f.Fd()))
		cmd.PrintErrln()
		return strings.TrimSpace(string(body)), err
	}
	body, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 4096))
	return strings.TrimSpace(string(body)), err
}

// hubAnswersAnchor says whether some hub in hub.yml keeps the registry
// anchored at anchor, so a mistyped anchor is never pinned.
func hubAnswersAnchor(ctx context.Context, opts *options, anchor string) error {
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return err
	}
	f, err := readHubs(dir)
	if err != nil {
		return err
	}
	for _, h := range f.Hubs {
		if head, err := fetchHead(ctx, h.Address); err == nil && head.Anchor == anchor {
			return nil
		}
	}
	return fmt.Errorf("no hub in %s keeps the registry anchored at %s: check the anchor, or deploy a hub with it first", hubFileName, anchor)
}

// CheckTrustRegistry is the doctor check that names the hubs still trusting
// auth.yml after this device moved to the registry: the weakness the
// registry removes stays until the last one moves.
const CheckTrustRegistry = "trust registry"

func trustRegistryCheck(ctx context.Context, opts *options) (doctor.Check, bool) {
	r, err := openRegistry(opts, io.Discard)
	if err != nil {
		return doctor.Check{Name: CheckTrustRegistry, Status: doctor.StatusWarn, Detail: err.Error()}, true
	}
	if r == nil {
		return doctor.Check{}, false
	}
	var behind, forked []string
	for _, h := range r.hubs {
		head, err := fetchHead(ctx, h.Address)
		switch {
		case err != nil && strings.Contains(err.Error(), "keeps no trust registry"):
			behind = append(behind, h.Name+" (trusts "+auth.FileName+")")
		case err != nil:
			behind = append(behind, h.Name+" (unreachable)")
		case head.Anchor != r.anchor:
			behind = append(behind, h.Name+" (another anchor)")
		default:
			if theirs, err := fetchLog(ctx, h.Address, r.signer); err == nil && theirs.Anchor == r.anchor {
				if _, _, err := trust.Merge(r.anchor, r.store.Log(), theirs.Entries); errors.Is(err, trust.ErrFork) {
					forked = append(forked, h.Name)
				}
			}
		}
	}
	if len(forked) > 0 {
		return doctor.Check{Name: CheckTrustRegistry, Status: doctor.StatusFail, Detail: strings.Join(forked, ", ") +
			": forked from this device's log with both branches revoking, so the hubs trust different devices: run `devmachine auth registry resolve`"}, true
	}
	if len(behind) == 0 {
		return doctor.Check{Name: CheckTrustRegistry, Status: doctor.StatusPass,
			Detail: fmt.Sprintf("every hub trusts the registry anchored at %s", r.anchor[:12])}, true
	}
	return doctor.Check{Name: CheckTrustRegistry, Status: doctor.StatusWarn, Detail: strings.Join(behind, ", ") +
		": anyone who can push to the configuration is trusted there until `devmachine hub deploy` gives it the anchor"}, true
}

// notInRegistry are the devices auth.yml trusts under a name and key the
// registry does not: freezing auth.yml would quietly drop them.
func notInRegistry(dir string, r *registry) []string {
	f, err := auth.Read(dir)
	if err != nil {
		return []string{auth.FileName + " (unreadable)"}
	}
	st, err := r.store.State()
	if err != nil {
		return []string{"the registry (no log)"}
	}
	var missing []string
	for _, d := range f.Devices {
		fp, err := d.Fingerprint()
		if err != nil {
			continue
		}
		t, ok := st.Find(fp)
		if !ok || t.Name != d.Name || t.Role != d.Role {
			missing = append(missing, d.Name)
			continue
		}
		if d.Role == auth.Sentinel && (t.Machine != d.MachineName() || t.Workspace != d.Workspace) {
			missing = append(missing, d.Name)
		}
	}
	return missing
}
