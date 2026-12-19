package serve

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/trust"
)

func trustKey(t *testing.T) ssh.Signer {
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

type trustWorld struct {
	alice    ssh.Signer
	recovery ssh.Signer
	genesis  trust.Entry
	store    *trust.Store
	hubKey   ssh.Signer
	handler  http.Handler
}

func newTrustWorld(t *testing.T) *trustWorld {
	t.Helper()
	w := &trustWorld{alice: trustKey(t), hubKey: trustKey(t)}
	w.recovery, _, _ = trust.NewRecovery()
	var anchor string
	var err error
	w.genesis, anchor, err = trust.Genesis(trust.Device{Name: "alice", Role: auth.Principal, Key: trust.PublicLine(w.alice.PublicKey())},
		w.alice, w.recovery, time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if w.store, err = trust.Open(t.TempDir(), anchor); err != nil {
		t.Fatal(err)
	}
	w.handler = Handler(&fakeBackend{}, Options{
		Clients: func() ([]Client, error) { return nil, nil },
		Devices: w.store.AuthFile,
		Trust:   &TrustOptions{Store: w.store, Readers: func() []ssh.PublicKey { return []ssh.PublicKey{w.hubKey.PublicKey()} }},
	})
	return w
}

func (w *trustWorld) do(t *testing.T, method, path string, body []byte, signer ssh.Signer) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if signer != nil {
		if err := auth.Sign(req, signer, body, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, req)
	return rec
}

func entryBody(t *testing.T, e trust.Entry) []byte {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTheGenesisEntryIsTakenBeforeAnybodyIsTrusted(t *testing.T) {
	w := newTrustWorld(t)
	if rec := w.do(t, http.MethodGet, "/v1/health", nil, w.alice); rec.Code != http.StatusUnauthorized {
		t.Fatalf("alice was trusted before the genesis entry: %d", rec.Code)
	}
	if rec := w.do(t, http.MethodPost, TrustPath, entryBody(t, w.genesis), nil); rec.Code != http.StatusCreated {
		t.Fatalf("genesis: %d %s", rec.Code, rec.Body)
	}
	if rec := w.do(t, http.MethodGet, "/v1/health", nil, w.alice); rec.Code != http.StatusOK {
		t.Fatalf("alice is not trusted after the genesis entry: %d %s", rec.Code, rec.Body)
	}
}

func TestAGenesisForAnotherAnchorIsRefused(t *testing.T) {
	w := newTrustWorld(t)
	other := newTrustWorld(t)
	if rec := w.do(t, http.MethodPost, TrustPath, entryBody(t, other.genesis), nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("a foreign genesis: %d %s", rec.Code, rec.Body)
	}
}

func TestOnlyTheRegistryDecidesWhoIsTrusted(t *testing.T) {
	w := newTrustWorld(t)
	w.do(t, http.MethodPost, TrustPath, entryBody(t, w.genesis), nil)
	pushed := trustKey(t)
	if rec := w.do(t, http.MethodGet, "/v1/health", nil, pushed); rec.Code != http.StatusUnauthorized {
		t.Fatalf("a key outside the registry was let in: %d", rec.Code)
	}
	state, _ := w.store.State()
	e, err := state.Write(trust.OpAdd, &trust.Device{Name: "laptop", Role: auth.Principal, Key: trust.PublicLine(pushed.PublicKey())}, "", w.alice, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rec := w.do(t, http.MethodPost, TrustPath, entryBody(t, e), nil); rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	if rec := w.do(t, http.MethodGet, "/v1/health", nil, pushed); rec.Code != http.StatusOK {
		t.Fatalf("the added device is not let in: %d", rec.Code)
	}
}

func TestAnEntryOnAnOldHeadIsAConflictWithTheLog(t *testing.T) {
	w := newTrustWorld(t)
	w.do(t, http.MethodPost, TrustPath, entryBody(t, w.genesis), nil)
	state, _ := w.store.State()
	first, _ := state.Write(trust.OpAdd, &trust.Device{Name: "laptop", Role: auth.Principal, Key: trust.PublicLine(trustKey(t).PublicKey())}, "", w.alice, time.Now())
	second, _ := state.Write(trust.OpAdd, &trust.Device{Name: "phone", Role: auth.Principal, Key: trust.PublicLine(trustKey(t).PublicKey())}, "", w.alice, time.Now())
	w.do(t, http.MethodPost, TrustPath, entryBody(t, first), nil)
	rec := w.do(t, http.MethodPost, TrustPath, entryBody(t, second), nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("a stale entry: %d %s", rec.Code, rec.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	head, _ := body["head"].(map[string]any)
	if head["next"] != float64(2) || head["head"] == "" {
		t.Fatalf("the conflict does not say where the log stands: %s", rec.Body)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("ssh-ed25519")) {
		t.Fatalf("an unsigned POST was answered with the log's keys: %s", rec.Body)
	}
}

func TestTheLogIsReadByATrustedDeviceOrAnotherHubOnly(t *testing.T) {
	w := newTrustWorld(t)
	w.do(t, http.MethodPost, TrustPath, entryBody(t, w.genesis), nil)
	if rec := w.do(t, http.MethodGet, TrustPath, nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned read: %d", rec.Code)
	}
	if rec := w.do(t, http.MethodGet, TrustPath, nil, trustKey(t)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("a stranger read the log: %d", rec.Code)
	}
	for name, s := range map[string]ssh.Signer{"alice": w.alice, "the other hub": w.hubKey} {
		rec := w.do(t, http.MethodGet, TrustPath, nil, s)
		var a LogAnswer
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &a) != nil || a.Next != 1 || a.Anchor != w.store.Anchor() {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := w.do(t, http.MethodGet, "/v1/health", nil, w.hubKey); rec.Code != http.StatusUnauthorized {
		t.Fatalf("another hub's key opened the API: %d", rec.Code)
	}
}

func TestAHubWithoutAnAnchorHasNoTrustPath(t *testing.T) {
	h := Handler(&fakeBackend{}, Options{Clients: func() ([]Client, error) { return nil, nil }, Devices: func() (auth.File, error) { return auth.File{}, nil }})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, TrustPath, bytes.NewReader([]byte("{}"))))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("the trust path answered without an anchor: %d", rec.Code)
	}
}

func TestWhereTheLogStandsIsReadWithoutASignatureAndWithoutKeys(t *testing.T) {
	w := newTrustWorld(t)
	w.do(t, http.MethodPost, TrustPath, entryBody(t, w.genesis), nil)
	rec := w.do(t, http.MethodGet, TrustHeadPath, nil, nil)
	var h HeadAnswer
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &h) != nil || h.Next != 1 || h.Head != w.store.Anchor() {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("ssh-")) {
		t.Fatalf("the head names keys: %s", rec.Body)
	}
}
