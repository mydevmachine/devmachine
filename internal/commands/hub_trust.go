package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/serve"
	"github.com/mydevmachine/devmachine/internal/trust"
)

// trustExchangeEvery is how often a hub with a trust anchor reads the other
// hubs' logs and merges them into its own.
var trustExchangeEvery = time.Minute

// otherHubs are the hubs in hub.yml other than the one holding self's key.
// hub.yml is in git, so it only says where to look and who may read: what a
// hub adopts is verified from the anchor.
func otherHubs(dir string, self ssh.PublicKey) []hubEntry {
	f, err := readHubs(dir)
	if err != nil {
		return nil
	}
	mine := ssh.FingerprintSHA256(self)
	var others []hubEntry
	for _, h := range f.Hubs {
		pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(h.Key))
		if err != nil || ssh.FingerprintSHA256(pub) == mine {
			continue
		}
		others = append(others, h)
	}
	return others
}

func hubReaders(dir string, self ssh.PublicKey) func() []ssh.PublicKey {
	return func() []ssh.PublicKey {
		var keys []ssh.PublicKey
		for _, h := range otherHubs(dir, self) {
			if pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(h.Key)); err == nil {
				keys = append(keys, pub)
			}
		}
		return keys
	}
}

// exchangeTrust merges every other hub's log into store, every interval.
func exchangeTrust(ctx context.Context, store *trust.Store, dir string, signer ssh.Signer, every time.Duration, log io.Writer) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		exchangeOnce(ctx, store, dir, signer, log)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func exchangeOnce(ctx context.Context, store *trust.Store, dir string, signer ssh.Signer, log io.Writer) {
	for _, h := range otherHubs(dir, signer.PublicKey()) {
		theirs, err := fetchLog(ctx, h.Address, signer)
		if err != nil {
			fmt.Fprintf(log, "trust: reading %s: %v\n", h.Name, err)
			continue
		}
		if theirs.Anchor != store.Anchor() {
			fmt.Fprintf(log, "trust: %s has another anchor; not merged\n", h.Name)
			continue
		}
		changed, err := store.Adopt(theirs.Entries)
		if errors.Is(err, trust.ErrFork) {
			fmt.Fprintf(log, "trust: %s: %v; the hubs trust different devices until a principal runs `devmachine auth registry resolve`\n", h.Name, err)
			continue
		}
		if err != nil {
			fmt.Fprintf(log, "trust: merging %s: %v\n", h.Name, err)
			continue
		}
		if changed {
			fmt.Fprintf(log, "trust: merged %s\n", h.Name)
		}
	}
}

func fetchLog(ctx context.Context, address string, signer ssh.Signer) (serve.LogAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(address, "/")+serve.TrustPath, nil)
	if err != nil {
		return serve.LogAnswer{}, err
	}
	if err := auth.Sign(req, signer, nil, now()); err != nil {
		return serve.LogAnswer{}, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return serve.LogAnswer{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return serve.LogAnswer{}, fmt.Errorf("answered %s", resp.Status)
	}
	var a serve.LogAnswer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&a); err != nil {
		return serve.LogAnswer{}, fmt.Errorf("reading the log: %w", err)
	}
	return a, nil
}
