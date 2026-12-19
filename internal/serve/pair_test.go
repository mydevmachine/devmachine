package serve

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/pair"
	"github.com/mydevmachine/devmachine/internal/sessions"
)

func newSigner(t *testing.T) ssh.Signer {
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

func pairingHub(t *testing.T, k *keyring) (http.Handler, *pair.Store, ssh.Signer) {
	t.Helper()
	store, err := pair.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hubKey := newSigner(t)
	h := Handler(&fakeBackend{}, Options{
		Clients: OneToken(token),
		Devices: func() (auth.File, error) { return k.file, nil },
		Hub:     hub.NewRegistry(hub.NewBroker()),
		Pair:    &PairOptions{Store: store, Signer: hubKey},
	})
	return h, store, hubKey
}

func TestADeviceJoinsWithATicketAndAPrincipalsApproval(t *testing.T) {
	k := newKeyring(t, map[string]auth.Role{"mac": auth.Principal, "server": auth.Sentinel})
	h, _, hubKey := pairingHub(t, &k)
	ticket, _ := pair.NewTicketValue()
	if code, body := signedCall(t, h, k, "server", "POST", PairPrefix+"tickets", `{"hash":"`+pair.Hash(ticket)+`"}`); code != http.StatusForbidden {
		t.Fatalf("a sentinel made a ticket: %d %v", code, body)
	}
	if code, body := signedCall(t, h, k, "mac", "POST", PairPrefix+"tickets", `{"hash":"`+pair.Hash(ticket)+`","name":"phone"}`); code != http.StatusCreated {
		t.Fatalf("making a ticket: %d %v", code, body)
	}
	phone := newSigner(t)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(phone.PublicKey())))
	code, body := call(t, h, "POST", PairPrefix+"requests", `{"ticket":"`+ticket+`","key":"`+line+`"}`, map[string]string{"Authorization": ""})
	if code != http.StatusCreated || body["code"] != pair.Code(line) || body["name"] != "phone" {
		t.Fatalf("redeeming: %d %v", code, body)
	}
	id := body["id"].(string)
	sig := body["signature"].(string)
	if err := auth.VerifyBytes(hubKey.PublicKey(), pair.AnswerBytes(id, ssh.FingerprintSHA256(phone.PublicKey()), pair.Hash(ticket), auth.Principal, "phone"), sig); err != nil {
		t.Fatalf("the hub's answer does not verify: %v", err)
	}
	stateOf := func(s ssh.Signer) (int, string) {
		req := httptest.NewRequest("GET", PairPrefix+"requests/"+id+"/state", nil)
		if err := auth.Sign(req, s, nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, got := stateOf(phone); code != http.StatusOK || !strings.Contains(got, `"state":"pending"`) {
		t.Fatalf("the phone's own state: %d %s", code, got)
	}
	if code, _ := stateOf(newSigner(t)); code != http.StatusUnauthorized {
		t.Fatalf("another key read the state: %d", code)
	}
	if code, body := signedCall(t, h, k, "mac", "GET", PairPrefix+"requests", ""); code != http.StatusOK || len(body["requests"].([]any)) != 1 {
		t.Fatalf("pending: %d %v", code, body)
	}
	if code, body := signedCall(t, h, k, "mac", "POST", PairPrefix+"requests/"+id+"/approve", "{}"); code != http.StatusOK || body["state"] != "approved" {
		t.Fatalf("approving: %d %v", code, body)
	}
	if code, got := stateOf(phone); code != http.StatusOK || !strings.Contains(got, `"state":"approved"`) {
		t.Fatalf("after approval: %d %s", code, got)
	}
	again, _ := pair.NewTicketValue()
	if code, body := signedCall(t, h, k, "mac", "POST", PairPrefix+"tickets", `{"hash":"`+pair.Hash(again)+`","name":"mac"}`); code != http.StatusCreated {
		t.Fatalf("making a second ticket: %d %v", code, body)
	}
	if code, body := call(t, h, "POST", PairPrefix+"requests", `{"ticket":"`+again+`","key":"`+strings.TrimSpace(string(ssh.MarshalAuthorizedKey(newSigner(t).PublicKey())))+`"}`, map[string]string{"Authorization": ""}); code != http.StatusConflict {
		t.Fatalf("a ticket naming a trusted device was taken: %d %v", code, body)
	}
	if code, _ := call(t, h, "POST", PairPrefix+"tickets", `{"hash":"`+pair.Hash(ticket)+`"}`, nil); code != http.StatusForbidden {
		t.Fatalf("a token made a ticket: %d", code)
	}
}

func TestRevokingADeviceRefusesItAndEndsWhatItHasOpen(t *testing.T) {
	k := newKeyring(t, map[string]auth.Role{"mac": auth.Principal, "phone": auth.Principal})
	store, err := pair.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	ended := make(chan struct{})
	b := &followBackend{fakeBackend: &fakeBackend{}}
	h := Handler(blockingFollow{followBackend: b, opened: opened, ended: ended}, Options{
		Clients: OneToken(token),
		Devices: func() (auth.File, error) { return k.file, nil },
		Pair:    &PairOptions{Store: store, Signer: newSigner(t)},
	})
	req := httptest.NewRequest("GET", "/v1/workspaces/alice/sessions/work/stream", nil)
	if err := auth.Sign(req, k.signers["phone"], nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	go h.ServeHTTP(httptest.NewRecorder(), req)
	<-opened
	fp := ssh.FingerprintSHA256(k.signers["phone"].PublicKey())
	if code, body := signedCall(t, h, k, "mac", "POST", PairPrefix+"revoke", `{"fingerprint":"`+fp+`"}`); code != http.StatusOK {
		t.Fatalf("revoking: %d %v", code, body)
	}
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("the revoked device's stream went on")
	}
	if code, _ := signedCall(t, h, k, "phone", "GET", "/v1/machines", ""); code != http.StatusUnauthorized {
		t.Fatalf("a revoked device was answered: %d", code)
	}
	if code, _ := signedCall(t, h, k, "mac", "GET", "/v1/machines", ""); code != http.StatusOK {
		t.Fatalf("the other device was cut off too: %d", code)
	}
}

type blockingFollow struct {
	*followBackend
	opened, ended chan struct{}
}

func (b blockingFollow) Follow(ctx context.Context, _, _ string, _ func(sessions.Frame) error) error {
	close(b.opened)
	<-ctx.Done()
	close(b.ended)
	return ctx.Err()
}

func TestAHubWithoutPairingHasNoPairingCalls(t *testing.T) {
	k := newKeyring(t, map[string]auth.Role{"mac": auth.Principal})
	h := hubHandler(k, hub.NewRegistry(hub.NewBroker()))
	if code, _ := call(t, h, "POST", PairPrefix+"requests", `{}`, map[string]string{"Authorization": ""}); code != http.StatusUnauthorized {
		t.Fatalf("redeeming on a hub without pairing: %d", code)
	}
	if code, _ := signedCall(t, h, k, "mac", "POST", PairPrefix+"tickets", `{}`); code != http.StatusNotFound {
		t.Fatalf("a ticket on a hub without pairing: %d", code)
	}
}
