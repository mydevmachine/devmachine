package serve

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/sessions"
	"golang.org/x/crypto/ssh"
)

type keyring struct {
	file    auth.File
	signers map[string]ssh.Signer
}

func newKeyring(t *testing.T, devices map[string]auth.Role) keyring {
	t.Helper()
	k := keyring{signers: map[string]ssh.Signer{}}
	for name, role := range devices {
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		s, err := ssh.NewSignerFromKey(private)
		if err != nil {
			t.Fatal(err)
		}
		line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))
		if err := k.file.Add(auth.Device{Name: name, Role: role, Key: line}); err != nil {
			t.Fatal(err)
		}
		k.signers[name] = s
	}
	return k
}

func hubHandler(k keyring, reg *hub.Registry) http.Handler {
	return Handler(&fakeBackend{}, Options{
		Clients: OneToken(token),
		Devices: func() (auth.File, error) { return k.file, nil },
		Hub:     reg,
	})
}

func signedCall(t *testing.T, h http.Handler, k keyring, who, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if err := auth.Sign(req, k.signers[who], []byte(body), time.Now()); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	return rec.Code, got
}

func TestAPrincipalsSignatureOpensTheAPIInPlaceOfAToken(t *testing.T) {
	k := newKeyring(t, map[string]auth.Role{"alice-mac": auth.Principal})
	h := hubHandler(k, hub.NewRegistry(hub.NewBroker()))
	code, body := signedCall(t, h, k, "alice-mac", "GET", "/v1/machines", "")
	if code != http.StatusOK {
		t.Fatalf("got %d %v", code, body)
	}
}

func TestEachKeyOpensOnlyItsOwnSideOfTheHub(t *testing.T) {
	k := newKeyring(t, map[string]auth.Role{"alice-mac": auth.Principal, "server": auth.Sentinel})
	h := hubHandler(k, hub.NewRegistry(hub.NewBroker()))
	if code, body := signedCall(t, h, k, "server", "GET", "/v1/machines", ""); code != http.StatusForbidden {
		t.Fatalf("a sentinel read the machines: %d %v", code, body)
	}
	if code, body := signedCall(t, h, k, "alice-mac", "POST", "/v1/sentinel/beat", `{"version":"1"}`); code != http.StatusForbidden {
		t.Fatalf("a principal posted a beat: %d %v", code, body)
	}
	if code, body := call(t, h, "POST", "/v1/sentinel/beat", `{"version":"1"}`, nil); code != http.StatusForbidden {
		t.Fatalf("a token posted a beat: %d %v", code, body)
	}
	if code, body := signedCall(t, h, k, "server", "POST", "/v1/sentinel/beat", `{"version":"1"}`); code != http.StatusOK {
		t.Fatalf("the sentinel's own beat: %d %v", code, body)
	}
}

func TestATamperedOrUnknownSignatureIsRefused(t *testing.T) {
	k := newKeyring(t, map[string]auth.Role{"server": auth.Sentinel})
	h := hubHandler(k, hub.NewRegistry(hub.NewBroker()))
	req := httptest.NewRequest("POST", "/v1/sentinel/beat", strings.NewReader(`{"version":"2"}`))
	if err := auth.Sign(req, k.signers["server"], []byte(`{"version":"1"}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("a tampered body: %d", rec.Code)
	}
	stranger := newKeyring(t, map[string]auth.Role{"server": auth.Sentinel})
	if code, _ := signedCall(t, h, stranger, "server", "POST", "/v1/sentinel/beat", `{}`); code != http.StatusUnauthorized {
		t.Fatalf("an unknown key: %d", code)
	}
}

func TestASentinelStreamCarriesCallsForItsOwnMachine(t *testing.T) {
	k := newKeyring(t, map[string]auth.Role{"server": auth.Sentinel})
	reg := hub.NewRegistry(hub.NewBroker())
	reg.SetSigner(newKeyring(t, map[string]auth.Role{"hub": auth.Principal}).signers["hub"])
	srv := httptest.NewServer(hubHandler(k, reg))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/sentinel/stream", nil)
	if err := auth.Sign(req, k.signers["server"], nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	deadline := time.Now().Add(2 * time.Second)
	for !reg.Online("server") {
		if time.Now().After(deadline) {
			t.Fatal("the sentinel never came online")
		}
		time.Sleep(5 * time.Millisecond)
	}
	go func() { _, _ = reg.Call(ctx, "server", hub.Request{Op: "stats"}) }()
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			if !strings.Contains(data, `"op":"stats"`) || !strings.Contains(data, `"machine":"server"`) || !strings.Contains(data, `"signature":"`) {
				t.Fatalf("request %q", data)
			}
			return
		}
	}
	t.Fatal("no request reached the stream")
}

func TestASignedRequestIsAnsweredOnceOnly(t *testing.T) {
	k := newKeyring(t, map[string]auth.Role{"alice-mac": auth.Principal})
	h := hubHandler(k, hub.NewRegistry(hub.NewBroker()))
	req := httptest.NewRequest("GET", "/v1/machines", nil)
	if err := auth.Sign(req, k.signers["alice-mac"], nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{http.StatusOK, http.StatusUnauthorized} {
		again := req.Clone(req.Context())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, again)
		if rec.Code != want {
			t.Fatalf("send %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	// Two requests signed in the same second each carry their own nonce.
	if code, _ := signedCall(t, h, k, "alice-mac", "GET", "/v1/machines", ""); code != http.StatusOK {
		t.Fatal("a second request in the same second was refused")
	}
	unsigned := httptest.NewRequest("GET", "/v1/machines", nil)
	_ = auth.Sign(unsigned, k.signers["alice-mac"], nil, time.Now())
	unsigned.Header.Del(auth.NonceHeader)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, unsigned)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("a request with no nonce: %d", rec.Code)
	}
}

func TestASignedFileIsCheckedByItsHashAndHandedOverUnread(t *testing.T) {
	k := newKeyring(t, map[string]auth.Role{"phone": auth.Principal})
	b := &fakeBackend{}
	h := Handler(b, Options{Devices: func() (auth.File, error) { return k.file, nil }, Hub: hub.NewRegistry(hub.NewBroker())})
	body := strings.Repeat("x", maxBody+1)
	sum := sha256.Sum256([]byte(body))
	send := func(hash string) int {
		req := httptest.NewRequest("POST", "/v1/workspaces/alice/files?name=a.png", strings.NewReader(body))
		if err := auth.Sign(req, k.signers["phone"], []byte(body), time.Now()); err != nil {
			t.Fatal(err)
		}
		if hash != "" {
			req.Header.Set(auth.BodyHashHeader, hash)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := send(""); code != http.StatusUnauthorized || b.saved != "" {
		t.Fatalf("a signed file without its hash: %d, saved %d bytes", code, len(b.saved))
	}
	other := sha256.Sum256([]byte("another"))
	if code := send(hex.EncodeToString(other[:])); code != http.StatusUnauthorized || b.saved != "" {
		t.Fatalf("a signed file with another hash: %d", code)
	}
	if code := send(hex.EncodeToString(sum[:])); code != http.StatusCreated || b.saved != body || b.file.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("got %d, %d bytes, hash %q", code, len(b.saved), b.file.SHA256)
	}
}

func TestASentinelReadsOnlyTheInputOfferedToItsMachine(t *testing.T) {
	k := newKeyring(t, map[string]auth.Role{"server": auth.Sentinel, "laptop": auth.Sentinel})
	reg := hub.NewRegistry(hub.NewBroker())
	h := hubHandler(k, reg)
	id, withdraw, err := reg.Offer("server", strings.NewReader("a file"))
	if err != nil {
		t.Fatal(err)
	}
	defer withdraw()
	read := func(who string) (int, string) {
		req := httptest.NewRequest("GET", "/v1/sentinel/input/"+id, nil)
		if err := auth.Sign(req, k.signers[who], nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, _ := read("laptop"); code != http.StatusNotFound {
		t.Fatalf("another machine's sentinel: %d", code)
	}
	if code, got := read("server"); code != http.StatusOK || got != "a file" {
		t.Fatalf("its own sentinel: %d %q", code, got)
	}
	if code, _ := read("server"); code != http.StatusNotFound {
		t.Fatalf("read twice: %d", code)
	}
}

func TestTheSnapshotReadsTheSessionsFirstAndNamesTheEventToResumeFrom(t *testing.T) {
	k := newKeyring(t, map[string]auth.Role{"alice-mac": auth.Principal})
	reg := hub.NewRegistry(hub.NewBroker())
	var asked []string
	h := Handler(&fakeBackend{}, Options{
		Clients: func() ([]Client, error) { return nil, nil },
		Devices: func() (auth.File, error) { return k.file, nil }, Hub: reg,
		RefreshSessions: func(_ context.Context, scope []string) {
			asked = scope
			reg.Feed().Update("web", "main", []sessions.Session{{Name: "build"}}, nil)
		},
	})
	code, body := signedCall(t, h, k, "alice-mac", "GET", "/v1/events/snapshot?workspace=web", "")
	if code != http.StatusOK || len(asked) != 1 || asked[0] != "web" {
		t.Fatalf("%d %v, refreshed %v", code, body, asked)
	}
	id, _ := body["event_id"].(string)
	list, _ := body["workspaces"].([]any)
	if !strings.HasSuffix(id, ".1") || len(list) != 1 {
		t.Fatalf("snapshot %v", body)
	}
	if code, _ := call(t, h, "GET", "/v1/events/snapshot", "", map[string]string{"Authorization": ""}); code != http.StatusUnauthorized {
		t.Fatalf("an unsigned snapshot: %d", code)
	}
}
