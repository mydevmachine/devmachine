package commands

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/serve"
	"github.com/mydevmachine/devmachine/internal/trust"
)

func ed25519Signer(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type trustHub struct {
	key   ssh.Signer
	store *trust.Store
	srv   *httptest.Server
}

func TestHubsWithAnAnchorMergeEachOthersLogs(t *testing.T) {
	alice := ed25519Signer(t)
	recovery, _, _ := trust.NewRecovery()
	genesis, anchor, err := trust.Genesis(trust.Device{Name: "alice", Role: auth.Principal, Key: trust.PublicLine(alice.PublicKey())},
		alice, recovery, time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	hubs := map[string]*trustHub{}
	for _, name := range []string{"main-hub", "office-hub"} {
		h := &trustHub{key: ed25519Signer(t)}
		if h.store, err = trust.Open(t.TempDir(), anchor); err != nil {
			t.Fatal(err)
		}
		hubs[name] = h
	}
	var yml strings.Builder
	yml.WriteString("format: 1\nhubs:\n")
	for name, h := range hubs {
		h.srv = httptest.NewServer(serve.Handler(serveBackend{}, serve.Options{
			Clients: func() ([]serve.Client, error) { return nil, nil },
			Devices: h.store.AuthFile,
			Trust:   &serve.TrustOptions{Store: h.store, Readers: hubReaders(dir, h.key.PublicKey())},
		}))
		t.Cleanup(h.srv.Close)
		yml.WriteString("  - name: " + name + "\n    address: " + h.srv.URL + "\n    key: " + trust.PublicLine(h.key.PublicKey()) + "\n    since: 2026-12-19T00:00:00Z\n")
	}
	if err := os.WriteFile(filepath.Join(dir, hubFileName), []byte(yml.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	main, office := hubs["main-hub"], hubs["office-hub"]
	if err := main.store.Append(genesis); err != nil {
		t.Fatal(err)
	}
	state, _ := main.store.State()
	laptop := ed25519Signer(t)
	add, _ := state.Write(trust.OpAdd, &trust.Device{Name: "laptop", Role: auth.Principal, Key: trust.PublicLine(laptop.PublicKey())}, "", alice, time.Now())
	if err := main.store.Append(add); err != nil {
		t.Fatal(err)
	}

	var log bytes.Buffer
	exchangeOnce(t.Context(), office.store, dir, office.key, &log)
	got, err := office.store.State()
	if err != nil || got.Next != 2 {
		t.Fatalf("office did not adopt main's log: %+v %v\n%s", got, err, log.String())
	}
	if _, ok := got.Named("laptop"); !ok {
		t.Fatal("laptop is not trusted on office")
	}
	if !strings.Contains(log.String(), "trust: merged main-hub") {
		t.Fatalf("log: %s", log.String())
	}
}

func TestAHubWithAnotherAnchorIsNotMerged(t *testing.T) {
	mk := func() (*trust.Store, trust.Entry) {
		k := ed25519Signer(t)
		r, _, _ := trust.NewRecovery()
		g, a, err := trust.Genesis(trust.Device{Name: "alice", Role: auth.Principal, Key: trust.PublicLine(k.PublicKey())}, k, r, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		s, _ := trust.Open(t.TempDir(), a)
		return s, g
	}
	mine, _ := mk()
	theirs, theirGenesis := mk()
	_ = theirs.Append(theirGenesis)
	dir := t.TempDir()
	key, otherKey := ed25519Signer(t), ed25519Signer(t)
	srv := httptest.NewServer(serve.Handler(serveBackend{}, serve.Options{
		Clients: func() ([]serve.Client, error) { return nil, nil },
		Devices: theirs.AuthFile,
		Trust:   &serve.TrustOptions{Store: theirs, Readers: func() []ssh.PublicKey { return []ssh.PublicKey{key.PublicKey()} }},
	}))
	t.Cleanup(srv.Close)
	yml := "format: 1\nhubs:\n  - name: other-hub\n    address: " + srv.URL + "\n    key: " + trust.PublicLine(otherKey.PublicKey()) + "\n    since: 2026-12-19T00:00:00Z\n"
	_ = os.WriteFile(filepath.Join(dir, hubFileName), []byte(yml), 0o644)
	var log bytes.Buffer
	exchangeOnce(t.Context(), mine, dir, key, &log)
	if len(mine.Log()) != 0 || !strings.Contains(log.String(), "another anchor") {
		t.Fatalf("a foreign log was merged: %d\n%s", len(mine.Log()), log.String())
	}
}
