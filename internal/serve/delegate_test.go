package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/delegate"
	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/layer"
	"github.com/mydevmachine/devmachine/internal/sessions"
)

// rowsBackend is fakeBackend with workspaces as the real one lists them.
type rowsBackend struct {
	fakeBackend
	follow func(ctx context.Context) error
}

func (rowsBackend) Workspaces(context.Context) (any, error) {
	return []map[string]any{
		{"name": "alice", "machine": "main", "user": "alice", "settings": map[string]any{"secret.place": "203.0.113.9"}},
		{"name": "bob", "machine": "main", "user": "bob", "settings": map[string]any{"secret.place": "203.0.113.9"}},
		{"name": "carol", "machine": "office"},
	}, nil
}

func (b rowsBackend) Follow(ctx context.Context, _, _ string, send func(sessions.Frame) error) error {
	return b.follow(ctx)
}

type delegateHub struct {
	b    *rowsBackend
	h    http.Handler
	key  ssh.Signer
	list delegate.File
}

func newDelegateHub(t *testing.T, can delegate.Level, to ...string) *delegateHub {
	t.Helper()
	d := &delegateHub{b: &rowsBackend{}, key: newSigner(t)}
	d.list.Delegates = []delegate.Delegate{{Name: "alice", Key: string(ssh.MarshalAuthorizedKey(d.key.PublicKey())), To: to, Can: can}}
	reg := hub.NewRegistry(hub.NewBroker())
	d.h = Handler(d.b, Options{
		Clients:   func() ([]Client, error) { return nil, nil },
		Devices:   func() (auth.File, error) { return auth.File{Format: 1}, nil },
		Delegates: func() (delegate.File, error) { return d.list, nil },
		Private:   &PrivateOptions{Store: layer.Open(t.TempDir())},
		Hub:       reg,
	})
	return d
}

func (d *delegateHub) call(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if strings.Contains(path, "/files") {
		t.Fatal("use a hash for files")
	}
	if err := auth.Sign(r, d.key, []byte(body), time.Now()); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	d.h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

var workspaceCalls = []struct {
	level        delegate.Level
	method, path string
	body         string
}{
	{delegate.Read, "GET", "/sessions/web/screen", ""},
	{delegate.Sessions, "POST", "/sessions", `{"name":"web"}`},
	{delegate.Sessions, "POST", "/sessions/web/input", `{"text":"ls"}`},
	{delegate.Sessions, "DELETE", "/sessions/web", ""},
	{delegate.Run, "POST", "/run", `{"command":"ls"}`},
}

func TestADelegateDoesWhatItsLevelAllowsAndNothingMore(t *testing.T) {
	for _, can := range append([]delegate.Level{"later", ""}, delegate.Levels...) {
		d := newDelegateHub(t, can, "bob")
		for _, c := range workspaceCalls {
			code, body := d.call(t, c.method, "/v1/workspaces/bob"+c.path, c.body)
			if want := can.Allows(c.level); (code < 300) != want || !want && code != http.StatusForbidden {
				t.Errorf("%q, %s %s: %d %s", can, c.method, c.path, code, body)
			}
		}
	}
}

func TestADelegateReachesNoOtherWorkspaceOrCall(t *testing.T) {
	d := newDelegateHub(t, delegate.Run, "bob")
	for _, ws := range []string{"carol", "alice", "bob%2F..%2Fcarol", "carol%2Fsessions", "BOB", "bob%20", "%62ob%00"} {
		for _, c := range workspaceCalls {
			if code, body := d.call(t, c.method, "/v1/workspaces/"+ws+c.path, c.body); code < 300 {
				t.Errorf("%s %s%s: %d %s", c.method, ws, c.path, code, body)
			}
		}
	}
	for _, path := range []string{"/v1/machines", "/v1/machines/main/stats", "/v1/events", "/v1/events/snapshot", "/v1/config",
		"/v1/boards", "/v1/widgets", "/v1/apps", "/v1/private", "/v1/trust", "/v1/sentinel/stream", "/v1/sentinel/input/x",
		"/v1/sessions?workspace=carol", "/v1/sessions?workspace=bob&workspace=carol", "/v1/nothing"} {
		if code, body := d.call(t, "GET", path, ""); code != http.StatusForbidden && code != http.StatusUnauthorized && code != http.StatusNotFound {
			t.Errorf("GET %s: %d %s", path, code, body)
		}
	}
	for _, path := range []string{"/v1/private", "/v1/sentinel/answer", "/v1/pair/tickets"} {
		if code, body := d.call(t, "POST", path, "{}"); code < 400 {
			t.Errorf("POST %s: %d %s", path, code, body)
		}
	}
	if d.b.ran != "" || d.b.killed != "" || d.b.sentText != "" || d.b.created.Name != "" {
		t.Fatal("a refused call reached the backend")
	}
}

// Every call the API has is either open to a delegate on purpose or refused.
func TestAnOpenedCallIsOneTheAPIHas(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(openAPI, &doc); err != nil {
		t.Fatal(err)
	}
	for pattern := range delegateCalls {
		method, path, _ := strings.Cut(pattern, " ")
		if _, ok := doc.Paths[path][strings.ToLower(method)]; !ok {
			t.Errorf("%s is not a call", pattern)
		}
	}
}

func TestADelegateSeesOnlyItsWorkspacesAndNotTheirSettings(t *testing.T) {
	d := newDelegateHub(t, delegate.Read, "bob")
	code, body := d.call(t, "GET", "/v1/workspaces", "")
	if code != 200 || !strings.Contains(body, `"bob"`) || strings.Contains(body, "carol") || strings.Contains(body, "203.0.113.9") {
		t.Fatalf("%d %s", code, body)
	}
	if code, body := d.call(t, "GET", "/v1/sessions", ""); code != 200 || len(d.b.asked) != 1 || d.b.asked[0] != "bob" {
		t.Fatalf("%d %s asked %v", code, body, d.b.asked)
	}
}

func TestTakingADelegateAwayEndsWhatItHasOpen(t *testing.T) {
	was := delegateCheckEvery
	delegateCheckEvery = 10 * time.Millisecond
	t.Cleanup(func() { delegateCheckEvery = was })
	d := newDelegateHub(t, delegate.Read, "bob")
	gone := make(chan struct{})
	d.b.follow = func(ctx context.Context) error {
		close(gone)
		<-ctx.Done()
		return ctx.Err()
	}
	removed := make(chan struct{})
	list := d.list
	open := Options{
		Clients: func() ([]Client, error) { return nil, nil },
		Devices: func() (auth.File, error) { return auth.File{Format: 1}, nil },
		Delegates: func() (delegate.File, error) {
			select {
			case <-removed:
				return delegate.File{}, nil
			default:
				return list, nil
			}
		},
	}
	d.h = Handler(d.b, open)
	done := make(chan struct{})
	go func() {
		d.call(t, "GET", "/v1/workspaces/bob/sessions/web/stream", "")
		close(done)
	}()
	<-gone
	close(removed)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream outlived the delegate")
	}
	if code, _ := d.call(t, "GET", "/v1/workspaces", ""); code != http.StatusUnauthorized {
		t.Fatalf("a removed delegate: %d", code)
	}
}

func TestADelegateWithNoWorkspaceReadsNoSessions(t *testing.T) {
	d := newDelegateHub(t, delegate.Run)
	if code, body := d.call(t, "GET", "/v1/sessions", ""); code != http.StatusForbidden {
		t.Fatalf("%d %s, asked %v", code, body, d.b.asked)
	}
}

func TestASessionNameHoldingASlashIsRefusedWhole(t *testing.T) {
	d := newDelegateHub(t, delegate.Run, "bob")
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/sessions/web%2F..%2Fx/screen", ""}, {"DELETE", "/sessions/web%2Fx", ""}, {"POST", "/sessions/web%2Fx/input", `{"text":"x"}`},
	} {
		if code, body := d.call(t, c.method, "/v1/workspaces/bob"+c.path, c.body); code != http.StatusBadRequest {
			t.Errorf("%s %s: %d %s", c.method, c.path, code, body)
		}
	}
}
