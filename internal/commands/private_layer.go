package commands

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/delegate"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/layer"
	"github.com/mydevmachine/devmachine/internal/serve"
	"github.com/spf13/cobra"
)

// privateExchangeEvery is how often a hub copies the other hubs' private
// layer.
var privateExchangeEvery = time.Minute

var (
	// errNoHubLayer is a hub that holds no private layer yet.
	errNoHubLayer = errors.New("holds no private layer yet")
	// errHubTooOld is a hub from before hubs held it.
	errHubTooOld = errors.New("is too old to hold the private layer: update it with `devmachine update`")
	errMoved     = errors.New("another device published first")
)

func callPrivate(ctx context.Context, address string, signer ssh.Signer, method string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(address, "/")+serve.PrivatePath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if err := auth.Sign(req, signer, body, now()); err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}

// hubProblem reads the kind and the message of a hub's refusal.
func hubProblem(resp *http.Response) (kind, message string) {
	var p struct {
		Error struct {
			Kind    string `json:"kind"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&p)
	if p.Error.Message == "" {
		p.Error.Message = resp.Status
	}
	return p.Error.Kind, p.Error.Message
}

func fetchPrivate(ctx context.Context, address string, signer ssh.Signer) (layer.Layer, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := callPrivate(ctx, address, signer, http.MethodGet, nil)
	if err != nil {
		return layer.Layer{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		kind, message := hubProblem(resp)
		switch {
		case kind == "no-private-layer":
			return layer.Layer{}, errNoHubLayer
		case resp.StatusCode == http.StatusNotFound:
			return layer.Layer{}, errHubTooOld
		}
		return layer.Layer{}, errors.New(message)
	}
	var l layer.Layer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&l); err != nil {
		return layer.Layer{}, fmt.Errorf("reading its private layer: %w", err)
	}
	return l, nil
}

func postPrivate(ctx context.Context, address string, signer ssh.Signer, l layer.Layer) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, err := json.Marshal(l)
	if err != nil {
		return err
	}
	resp, err := callPrivate(ctx, address, signer, http.MethodPost, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated:
		return nil
	case http.StatusConflict:
		return errMoved
	case http.StatusNotFound:
		return errHubTooOld
	}
	_, message := hubProblem(resp)
	return errors.New(message)
}

// trustedDevicesFor is who this device trusts: the registry when it pinned
// one, auth.yml otherwise.
func trustedDevicesFor(dir string) (auth.File, error) {
	r, err := openRegistryIn(dir, io.Discard)
	if err != nil {
		return auth.File{}, err
	}
	if r != nil {
		return r.store.AuthFile()
	}
	return auth.Read(dir)
}

// principalSigner is this device's key, refused unless the network trusts it
// as a principal.
func principalSigner(dir string) (ssh.Signer, auth.File, error) {
	devices, err := trustedDevicesFor(dir)
	if err != nil {
		return nil, devices, err
	}
	stateDir, err := device.Dir()
	if err != nil {
		return nil, devices, err
	}
	signer, err := device.Key(stateDir)
	if err != nil {
		return nil, devices, err
	}
	d, ok := devices.Find(ssh.FingerprintSHA256(signer.PublicKey()))
	if !ok || d.Role != auth.Principal {
		return nil, devices, errors.New("this device is not a trusted principal: only one reads or changes the private layer. " +
			"`devmachine auth join` makes it one")
	}
	return signer, devices, nil
}

// privateSync is what one round of syncPrivate did.
type privateSync struct {
	Layer     layer.Layer
	Published bool
	Changed   bool
	// Missed are the hubs that did not take or give it, and why.
	Missed map[string]error
	// Saved is where a version that was not kept went, and Ours says it was
	// this computer's own.
	Saved string
	Ours  bool
}

// syncPrivate brings private.yml and the hubs together. What changed here
// since the last time is joined with what changed there, field by field, and
// the result is signed and sent to every hub that lacks it.
//
// replace lets this computer's version take the place of one that a device no
// longer trusted signed, and that this computer never took.
func syncPrivate(ctx context.Context, dir string, hubs []hubEntry, replace bool) (privateSync, error) {
	return syncPrivateWith(ctx, dir, hubs, replace, nil)
}

// syncPrivateWith is syncPrivate with a change of its own to the files the
// hubs hold beside private.yml, made on their latest version. Those need no
// split: a whole configuration leaves private.yml out of it.
func syncPrivateWith(ctx context.Context, dir string, hubs []hubEntry, replace bool, edit func(map[string]string) error) (privateSync, error) {
	saved, ours := "", false
	for range 3 {
		s, err := syncPrivateOnce(ctx, dir, hubs, replace, edit)
		if s.Saved != "" {
			saved, ours = s.Saved, s.Ours
		}
		if !errors.Is(err, errMoved) {
			s.Saved, s.Ours = saved, ours
			return s, err
		}
	}
	return privateSync{}, errors.New("the private layer kept changing on the hubs: try again")
}

type hubAnswer struct {
	hub   hubEntry
	layer *layer.Layer
	err   error
}

// askHubs reads every hub's layer at once, so one that is down costs its own
// timeout and not everybody's.
func askHubs(ctx context.Context, hubs []hubEntry, signer ssh.Signer) []hubAnswer {
	out := make([]hubAnswer, len(hubs))
	var wait sync.WaitGroup
	for i, h := range hubs {
		wait.Go(func() {
			l, err := fetchPrivate(ctx, h.Address, signer)
			out[i] = hubAnswer{hub: h, err: err}
			if err == nil {
				out[i].layer = &l
			}
		})
	}
	wait.Wait()
	return out
}

func syncPrivateOnce(ctx context.Context, dir string, hubs []hubEntry, replace bool, edit func(map[string]string) error) (privateSync, error) {
	out := privateSync{Missed: map[string]error{}}
	signer, devices, err := principalSigner(dir)
	if err != nil {
		return out, err
	}
	store := layer.OpenBase(dir)
	base, err := store.Held()
	if err != nil {
		return out, err
	}
	held := map[string]string{}
	var head *layer.Layer
	var untrusted []hubAnswer
	for _, a := range askHubs(ctx, hubs, signer) {
		if errors.Is(a.err, errNoHubLayer) {
			continue
		}
		if a.err == nil {
			a.err = a.layer.Verify(devices)
			if errors.Is(a.err, layer.ErrNotPrincipal) {
				held[a.hub.Name] = a.layer.Hash()
				untrusted = append(untrusted, a)
				continue
			}
		}
		if a.err != nil {
			out.Missed[a.hub.Name] = a.err
			continue
		}
		held[a.hub.Name] = a.layer.Hash()
		if head == nil || layer.Newer(*a.layer, *head) {
			head = a.layer
		}
	}
	if len(out.Missed) == len(hubs) {
		return out, errors.Join(errors.New("no hub gave its private layer"), missedError(out.Missed))
	}

	split, err := config.Guarded(dir)
	if err != nil {
		return out, err
	}
	var local []byte
	there := false
	if split {
		if local, there, err = config.ReadPrivate(dir); err != nil {
			return out, err
		}
	}
	// parents are the versions the next one is made from, the one whose
	// files count first.
	var parents []layer.Layer
	apart := false
	var otherFiles map[string]string
	switch {
	case base == nil && head == nil:
	case base == nil:
		parents = []layer.Layer{*head}
	case head == nil || base.Hash() == head.Hash() || base.Follows(*head):
		// Hubs that lost what they held, or that never had it, do not take
		// this computer back in time.
		head = base
		parents = []layer.Layer{*base}
	case head.Follows(*base):
		parents = []layer.Layer{*head}
	default:
		// Made apart, by devices that reached different hubs. The same rule
		// the hubs apply says which stays; the other is kept in a file.
		apart = true
		if layer.Newer(*head, *base) {
			parents = []layer.Layer{*head, *base}
			out.Ours = true
			mine := maps.Clone(base.Files)
			if there {
				mine[config.PrivateFileName] = string(local)
			}
			otherFiles = mine
			out.Saved, err = saveFiles(mine)
		} else {
			parents = []layer.Layer{*base, *head}
			otherFiles = head.Files
			out.Saved, err = saveFiles(head.Files)
			head = base
		}
		if err != nil {
			return out, err
		}
	}
	for _, a := range untrusted {
		if base != nil && (base.Hash() == a.layer.Hash() || base.Follows(*a.layer)) || head != nil && head.Follows(*a.layer) {
			// This computer checked it while its signer was trusted.
			continue
		}
		if !replace {
			return out, fmt.Errorf("%s holds %s of the private layer, which a device that is not trusted any more signed and this "+
				"computer never took. Nothing was changed. To put this computer's in its place, run `devmachine config sync --replace`: "+
				"it keeps the other one in a file", a.hub.Name, a.layer.Name())
		}
		if out.Saved, err = saveFiles(a.layer.Files); err != nil {
			return out, err
		}
		parents = append(parents, *a.layer)
	}

	files := map[string]string{}
	switch {
	case !split:
		if head != nil {
			files = maps.Clone(head.Files)
		}
	case head == nil && !there:
		return out, fmt.Errorf("neither this computer nor a hub holds %s: run this on the computer that split the configuration", config.PrivateFileName)
	case head == nil:
		files[config.PrivateFileName] = string(local)
	case !there, apart && out.Ours:
		files = maps.Clone(head.Files)
	default:
		var before map[string]string
		if base != nil {
			before = base.Files
		}
		ours := maps.Clone(head.Files)
		if base != nil {
			ours = maps.Clone(base.Files)
		}
		ours[config.PrivateFileName] = string(local)
		if files, err = layer.Merge(before, ours, head.Files); err != nil {
			var conflict layer.ConflictError
			if errors.As(err, &conflict) {
				return out, fmt.Errorf("%w. Nothing was changed. To take the network's, move %s away and run "+
					"`devmachine config sync` again; to keep this computer's, do that and make the change again",
					err, filepath.Join(dir, config.PrivateFileName))
			}
			return out, err
		}
	}
	body := []byte(files[config.PrivateFileName])
	// A whole config.yml has nothing to go together with.
	if split {
		if err := config.CheckPair(dir, body); err != nil {
			return out, fmt.Errorf("the private layer and the %s here do not go together, so nothing was changed; "+
				"bring the repository in step first, with `devmachine hub sync`: %w", config.FileName, err)
		}
	}

	if files == nil {
		files = map[string]string{}
	}
	if apart {
		if err := meetDelegates(files, otherFiles); err != nil {
			return out, err
		}
	}
	if edit != nil {
		if err := edit(files); err != nil {
			return out, err
		}
	}
	next := head
	if head == nil || len(parents) > 1 || head.Verify(devices) != nil || !layer.SameFiles(files, head.Files) {
		l, err := layer.Next(files, signer, now(), parents...)
		if err != nil {
			return out, err
		}
		next, out.Published = &l, true
	}
	took := 0
	for _, h := range hubs {
		if out.Missed[h.Name] != nil {
			continue
		}
		if held[h.Name] == next.Hash() {
			took++
			continue
		}
		err := postPrivate(ctx, h.Address, signer, *next)
		if errors.Is(err, errMoved) && took == 0 {
			return out, errMoved
		}
		if err != nil {
			out.Missed[h.Name] = err
			continue
		}
		took++
	}
	if took == 0 {
		return out, errors.Join(errors.New("no hub took the private layer"), missedError(out.Missed))
	}
	out.Layer = *next
	var was []byte
	if there {
		was = append([]byte{}, local...)
	}
	if split && (!there || string(body) != string(local)) {
		wrote, err := config.ReplacePrivate(dir, was, body)
		if err != nil {
			return out, err
		}
		if !wrote {
			// Another command changed it meanwhile: join that change too.
			return out, errMoved
		}
		out.Changed = true
	}
	return out, store.Set(*next)
}

func missedError(missed map[string]error) error {
	names := make([]string, 0, len(missed))
	for n := range missed {
		names = append(names, n)
	}
	slices.Sort(names)
	var errs []error
	for _, n := range names {
		errs = append(errs, fmt.Errorf("%s: %w", n, missed[n]))
	}
	return errors.Join(errs...)
}

// saveFiles keeps a version of the layer that was not chosen, beside this
// device's key: every file it had, one after the other.
func saveFiles(files map[string]string) (string, error) {
	stateDir, err := device.Dir()
	if err != nil {
		return "", err
	}
	var body strings.Builder
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(&body, "# %s\n%s\n", name, files[name])
	}
	// CreateTemp makes a file of its own, 0600, whatever was kept before.
	f, err := os.CreateTemp(stateDir, config.PrivateFileName+"."+now().UTC().Format("20060102T150405Z")+".*")
	if err != nil {
		return "", fmt.Errorf("keeping a copy of %s: %w", config.PrivateFileName, err)
	}
	_, err = f.WriteString(body.String())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", fmt.Errorf("keeping a copy of %s: %w", config.PrivateFileName, err)
	}
	return f.Name(), nil
}

// meetDelegates leaves in files only the access that both versions gave.
func meetDelegates(files, other map[string]string) error {
	a, err := delegate.Parse(files)
	if err != nil {
		return err
	}
	b, err := delegate.Parse(other)
	if err != nil {
		return err
	}
	return delegate.Meet(a, b).Put(files)
}

func newConfigSyncCmd(opts *options) *cobra.Command {
	var (
		replace bool
		hub     string
	)
	c := &cobra.Command{
		Use:   "sync",
		Short: "Bring " + config.PrivateFileName + " and the hubs together",
		Long: "In a split configuration the hubs hold " + config.PrivateFileName + ", signed by the device that last " +
			"changed it. This takes what other devices changed, sends what changed here, and joins the two when both " +
			"did. A field changed on both sides stops it, and nothing is written.\n\n" +
			"A change made with the CLI is sent by itself. Run this on a new computer, after an edit by hand, or to " +
			"see what the other devices changed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			f, err := readHubs(dir)
			if hub != "" && (errors.Is(err, errHubAddresses) || errors.Is(err, config.ErrNoPrivateLayer)) {
				// A new computer: hub.yml names the hubs, and only the
				// private layer says where they are.
				f, err = hubFile{Hubs: []hubEntry{{Name: hub, Address: hub}}}, nil
			}
			if err != nil {
				return err
			}
			split, err := config.Guarded(dir)
			if err != nil {
				return err
			}
			if !split {
				return errors.New("the configuration is not split, so there is no private layer: `devmachine config split` makes one")
			}
			if len(f.Hubs) == 0 {
				return fmt.Errorf("there is no hub to hold %s: `devmachine hub deploy` makes one", config.PrivateFileName)
			}
			s, err := syncPrivate(cmd.Context(), dir, f.Hubs, replace)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				missed := map[string]string{}
				for n, e := range s.Missed {
					missed[n] = e.Error()
				}
				return writeJSON(cmd.OutOrStdout(), map[string]any{"version": s.Layer.Version, "published": s.Published,
					"changed": s.Changed, "missed": missed, "saved": s.Saved})
			}
			reportPrivate(cmd.OutOrStdout(), s)
			return nil
		},
	}
	c.Flags().BoolVar(&replace, "replace", false,
		"put this computer's version in the place of one signed by a device that is not trusted any more")
	c.Flags().StringVar(&hub, "hub", "", "ask this hub, for a computer that does not know the hubs' addresses yet")
	return c
}

func reportPrivate(out io.Writer, s privateSync) {
	switch {
	case s.Published && s.Changed:
		fmt.Fprintf(out, "Joined with what other devices changed, and sent to the hubs: %s.\n", s.Layer.Name())
	case s.Published:
		fmt.Fprintf(out, "Sent to the hubs: %s.\n", s.Layer.Name())
	case s.Changed:
		fmt.Fprintf(out, "Taken from the hubs: %s.\n", s.Layer.Name())
	default:
		fmt.Fprintf(out, "Already in step: %s.\n", s.Layer.Name())
	}
	reportMissed(out, s)
}

func reportMissed(out io.Writer, s privateSync) {
	names := make([]string, 0, len(s.Missed))
	for n := range s.Missed {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		fmt.Fprintf(out, "%s was left out, and copies it from another hub later: %v\n", n, s.Missed[n])
	}
	if s.Saved == "" {
		return
	}
	if s.Ours {
		fmt.Fprintf(out, "Another device's version was made apart from this computer's, and the network kept that one. "+
			"This computer's is in %s: make its changes again if you still want them. Delegates kept only what both allowed.\n", s.Saved)
		return
	}
	fmt.Fprintf(out, "This computer's version was kept over another one made apart from it, which is in %s: "+
		"look there for changes to make again. Delegates kept only what both allowed.\n", s.Saved)
}

// takePrivateFirst takes the private layer before a device stops being
// trusted: what that device signed is good until then, and is signed again
// by this one afterwards.
func takePrivateFirst(cmd *cobra.Command, opts *options) {
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return
	}
	if base, err := layer.OpenBase(dir).Held(); err != nil || base == nil {
		return
	}
	f, err := readHubs(dir)
	if err != nil || len(f.Hubs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 20*time.Second)
	defer cancel()
	if _, err := syncPrivate(ctx, dir, f.Hubs, false); err != nil {
		cmd.PrintErrf("Could not take the private layer first, so a change that device made to it may be missing here: %v\n", err)
	}
}

// publishBudget is the longest a command waits, once it is done, to send the
// private layer it changed.
const publishBudget = 8 * time.Second

// publishPrivate sends a private layer that the command just run changed.
// It never fails that command: what was not sent is sent by the next one.
func publishPrivate(cmd *cobra.Command, opts *options) {
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return
	}
	base, err := layer.OpenBase(dir).Held()
	if err != nil || base == nil {
		return
	}
	f, err := readHubs(dir)
	if errors.Is(err, errHubAddresses) {
		cmd.PrintErrf("A change to %s stays on this computer: %v\n", config.PrivateFileName, err)
		return
	}
	if err != nil || len(f.Hubs) == 0 {
		return
	}
	local, _, err := config.ReadPrivate(dir)
	if err != nil {
		return
	}
	split := config.IsSplit(dir)
	edited := split && string(local) != base.Files[config.PrivateFileName]
	if !edited {
		devices, err := trustedDevicesFor(dir)
		if err != nil || !errors.Is(base.Verify(devices), layer.ErrNotPrincipal) {
			return
		}
		if _, _, err := principalSigner(dir); err != nil {
			// A hub's own copy, for one: a principal signs it again.
			return
		}
	}
	only := func(why string) {
		cmd.PrintErrf("The change to %s is on this computer only: %s\nSend it with `devmachine config sync`.\n", config.PrivateFileName, why)
	}
	// While the hubs are away, not every command waits for them again.
	tried := filepath.Join(dir, "cache", "private-unsent")
	sum := sha256.Sum256(local)
	mark := hex.EncodeToString(sum[:])
	if info, err := os.Stat(tried); err == nil && now().Sub(info.ModTime()) < time.Minute {
		if last, _ := os.ReadFile(tried); string(last) == mark {
			only("it was not sent less than a minute ago")
			return
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(cmd.Context()), publishBudget)
	defer cancel()
	s, err := syncPrivate(ctx, dir, f.Hubs, false)
	if err != nil {
		_ = os.WriteFile(tried, []byte(mark), 0o600)
		only(err.Error())
		return
	}
	_ = os.Remove(tried)
	if s.Changed {
		reportPrivate(cmd.ErrOrStderr(), s)
		return
	}
	reportMissed(cmd.ErrOrStderr(), s)
}

// hubsHoldPrivate refuses a split while any hub is down or too old: it would
// pull a config.yml it cannot use.
func hubsHoldPrivate(ctx context.Context, hubs []hubEntry) error {
	var errs []error
	for _, h := range hubs {
		caps, err := hubCapabilities(ctx, h.Address)
		if err == nil && !slices.Contains(caps, serve.CapPrivate) {
			err = errHubTooOld
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", h.Name, err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("every hub must be up and able to hold the private layer before the split:\n%w", errors.Join(errs...))
	}
	return nil
}

func hubCapabilities(ctx context.Context, address string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := signedGetAt(ctx, address, "/v1/health")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, message := hubProblem(resp)
		return nil, errors.New(message)
	}
	var body struct {
		Capabilities []string `json:"capabilities"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body); err != nil {
		return nil, fmt.Errorf("reading its health: %w", err)
	}
	return body.Capabilities, nil
}

func splitToEveryHub(cmd *cobra.Command, dir string, hubs []hubEntry) error {
	s, err := syncPrivate(cmd.Context(), dir, hubs, false)
	if err != nil {
		return err
	}
	if len(s.Missed) > 0 {
		return fmt.Errorf("not every hub took the private layer:\n%w", missedError(s.Missed))
	}
	return nil
}

// giveHubPrivate sends the private layer to a hub just deployed, which reads
// a split config.yml and can answer nothing until it has the rest.
func giveHubPrivate(ctx context.Context, cmd *cobra.Command, dir string, h hubEntry) error {
	var err error
	for range 30 {
		if _, err = hubCapabilities(ctx, h.Address); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if err == nil {
		err = hubsHoldPrivate(ctx, []hubEntry{h})
	}
	if err != nil {
		return fmt.Errorf("the hub runs, but it has no private layer, so it cannot answer for any machine yet: "+
			"run `devmachine config sync` once it answers: %w", err)
	}
	f, err := readHubs(dir)
	if err != nil {
		return err
	}
	s, err := syncPrivate(ctx, dir, f.Hubs, false)
	if err == nil {
		err = s.Missed[h.Name]
	}
	if err != nil {
		return fmt.Errorf("the hub runs, but it did not take the private layer: run `devmachine config sync`: %w", err)
	}
	cmd.PrintErrf("The hub holds the private layer: %s.\n", s.Layer.Name())
	return nil
}

// activatePrivate puts the layer a hub holds in the configuration it answers
// from, once it goes together with the config.yml that git brought. Until
// then the hub keeps the pair it has. On a computer that is a hub and a
// principal's own, a private.yml changed here is left for `config sync`.
func activatePrivate(dir string, store *layer.Store, log io.Writer) {
	say := func(format string, args ...any) { fmt.Fprintf(log, "private layer: "+format+"\n", args...) }
	held, err := store.Held()
	if err != nil {
		say("%v", err)
		return
	}
	if held == nil {
		return
	}
	split, err := config.Guarded(dir)
	if err != nil {
		say("%v", err)
		return
	}
	local, there, err := config.ReadPrivate(dir)
	if err != nil {
		say("%v", err)
		return
	}
	bases := layer.OpenBase(dir)
	base, err := bases.Held()
	if err != nil {
		say("%v", err)
		return
	}
	body, has := held.Files[config.PrivateFileName]
	ours := there && (base == nil || string(local) != base.Files[config.PrivateFileName]) && string(local) != body
	switch {
	case ours:
		say("%s was changed on this computer: `devmachine config sync` joins it with %s", config.PrivateFileName, held.Name())
	case !split && there:
		// The configuration was joined again: config.yml has it all.
		dropped, err := config.DropPrivate(dir, local)
		if err != nil {
			say("%v", err)
		} else if dropped {
			say("%s holds the whole configuration again", config.FileName)
		}
	case !split || !has:
	case there && string(local) == body:
		if base == nil || base.Hash() != held.Hash() {
			if err := bases.Set(*held); err != nil {
				say("%v", err)
			}
		}
	default:
		if err := config.CheckPair(dir, []byte(body)); err != nil {
			say("%s waits for the %s that goes with it: %v", held.Name(), config.FileName, err)
			return
		}
		var was []byte
		if there {
			was = append([]byte{}, local...)
		}
		wrote, err := config.ReplacePrivate(dir, was, []byte(body))
		if err == nil && wrote {
			err = bases.Set(*held)
		}
		if err != nil {
			say("%v", err)
			return
		}
		if wrote {
			say("using %s", held.Name())
		}
	}
}

// exchangePrivate copies the other hubs' private layer, every interval.
func exchangePrivate(ctx context.Context, store *layer.Store, dir string, signer ssh.Signer, devices func() (auth.File, error),
	every time.Duration, log io.Writer, changed func()) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if copyPrivate(ctx, store, dir, signer, devices, log) {
			changed()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func copyPrivate(ctx context.Context, store *layer.Store, dir string, signer ssh.Signer, devices func() (auth.File, error), log io.Writer) bool {
	took := false
	for _, h := range otherHubs(dir, signer.PublicKey()) {
		if h.Address == "" {
			continue
		}
		l, err := fetchPrivate(ctx, h.Address, signer)
		if errors.Is(err, errNoHubLayer) || errors.Is(err, errHubTooOld) || ctx.Err() != nil {
			continue
		}
		var changed bool
		if err == nil {
			var trusted auth.File
			if trusted, err = devices(); err == nil {
				changed, err = store.Adopt(l, trusted)
			}
		}
		if err != nil {
			fmt.Fprintf(log, "private layer: copying %s: %v\n", h.Name, err)
			continue
		}
		took = took || changed
	}
	return took
}
