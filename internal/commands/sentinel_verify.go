package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/sentinel"
	"github.com/mydevmachine/devmachine/internal/trust"
)

// sentinelVerify is how a sentinel checks the device behind a change: its
// own copy of the trust registry, the accounts pinned at deploy, and when
// the hub's own commands stop being run.
type sentinelVerify struct {
	Anchor   string
	Accounts []string
	Until    string
	// Head is the registry's last entry as the deploying device verified
	// it: the sentinel's copy takes no log without it.
	Head string
}

func (s sentinelVerify) on() bool { return s.Anchor != "" }

// args are the `sentinel run` flags that carry it, for the service.
func (s sentinelVerify) args() []string {
	if !s.on() {
		return nil
	}
	out := []string{"--trust-anchor", s.Anchor}
	for _, a := range s.Accounts {
		out = append(out, "--account", a)
	}
	if s.Until != "" {
		out = append(out, "--hub-commands-until", s.Until)
	}
	if s.Head != "" {
		out = append(out, "--trust-head", s.Head)
	}
	return out
}

// parse checks the flags and gives the check they describe, without its
// registry.
func (s sentinelVerify) parse() (*sentinel.Verifier, error) {
	if !validAnchor.MatchString(s.Anchor) {
		return nil, fmt.Errorf("%q is not an anchor: it is 64 hexadecimal characters", s.Anchor)
	}
	accounts := map[string]string{}
	for _, a := range s.Accounts {
		ws, account, ok := strings.Cut(a, "=")
		if !ok || config.ValidAccountName(ws) != nil || config.ValidAccountName(account) != nil {
			return nil, fmt.Errorf("%q is not workspace=account", a)
		}
		accounts[ws] = account
	}
	v := &sentinel.Verifier{Accounts: accounts}
	if s.Head != "" {
		if _, err := trust.ParseHead(s.Head); err != nil {
			return nil, err
		}
	}
	if s.Until != "" {
		t, err := time.Parse(time.RFC3339, s.Until)
		if err != nil {
			return nil, fmt.Errorf("--hub-commands-until is a time such as 2027-02-01T00:00:00Z: %w", err)
		}
		v.HubCommandsUntil = t
	}
	return v, nil
}

// verifier opens the registry copy in dir and the check that reads it.
func (s sentinelVerify) verifier(dir string) (*sentinel.Verifier, *trust.Store, error) {
	v, err := s.parse()
	if err != nil {
		return nil, nil, err
	}
	store, err := trust.Open(dir, s.Anchor)
	if err != nil {
		return nil, nil, err
	}
	if s.Head != "" {
		h, _ := trust.ParseHead(s.Head)
		store.Pin(h)
	}
	v.Devices = store.AuthFile
	v.SeenFile = filepath.Join(dir, "seen-changes")
	return v, store, nil
}

// registryHead is the last entry of this device's copy of the registry, as
// a deploy pins it. A device that pinned an anchor but holds no entry yet
// cannot say which branch is the network's, so it deploys nothing.
func registryHead(stateDir, anchor string) (string, error) {
	store, err := trust.Open(stateDir, anchor)
	if err != nil {
		return "", err
	}
	h, err := trust.HeadOf(store.Log())
	if err != nil {
		return "", err
	}
	if h.Seq == 0 {
		return "", errors.New("this device pinned a trust registry but holds none of its entries yet: " +
			"run `devmachine auth registry status` to fetch them, then deploy again")
	}
	return h.String(), nil
}

// accountsOn lists each workspace on a machine with its account, as `sentinel
// run --account` takes them.
func accountsOn(workspaces map[string]string) []string {
	out := make([]string, 0, len(workspaces))
	for ws, account := range workspaces {
		out = append(out, ws+"="+account)
	}
	sort.Strings(out)
	return out
}

// verifies says the sentinel holds a registry it can check devices against.
func verifies(store *trust.Store) func() bool {
	return func() bool {
		_, err := store.State()
		return err == nil
	}
}

// syncRegistry keeps the sentinel's copy current from every hub it answers:
// each hub's log is verified from the anchor and merged as hubs merge them.
//
// Until its copy verifies, it asks again sooner, from registryRetry doubling
// up to a minute: right after a deploy the copy lacks the pinned head, and
// with the cut-over past, the sentinel refuses every change until it has it.
// A hub's error is logged when it changes, not on every pass.
func syncRegistry(ctx context.Context, store *trust.Store, hubs []hubTarget, signer ssh.Signer, log io.Writer) {
	last := map[string]string{}
	wait := registryRetry
	for {
		for _, h := range hubs {
			err := adoptFrom(ctx, store, h.URL, signer)
			if ctx.Err() != nil {
				return
			}
			msg := ""
			if err != nil {
				msg = err.Error()
			}
			if msg != "" && msg != last[h.URL] {
				fmt.Fprintf(log, "reading the trust registry from %s: %v\n", h.URL, err)
			}
			last[h.URL] = msg
		}
		if _, err := store.State(); err != nil {
			wait = min(wait*2, time.Minute)
		} else {
			wait = time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// registryRetry is half how soon a sentinel whose copy does not verify yet
// first asks its hubs for the registry again; each miss doubles the wait, up
// to a minute.
var registryRetry = time.Second

func adoptFrom(ctx context.Context, store *trust.Store, address string, signer ssh.Signer) error {
	a, err := fetchLog(ctx, address, signer)
	if err != nil {
		return err
	}
	if a.Anchor != store.Anchor() {
		return errors.New("the hub holds a registry with another anchor")
	}
	_, err = store.Adopt(a.Entries)
	return err
}
