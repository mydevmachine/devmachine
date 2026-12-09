package commands

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/remote"
)

const serveTestToken = "0123456789abcdef0123456789abcdef"

func tokenFile(t *testing.T, body string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestServeRefusesAnAddressOtherComputersReach(t *testing.T) {
	_, err := execute(t, "--config", configWith(t, sessionsConfig), "remote", "serve", "--listen", "0.0.0.0:7433",
		"--token-file", tokenFile(t, serveTestToken, 0o600))
	if err == nil || !strings.Contains(err.Error(), "not a loopback address") {
		t.Fatalf("got %v", err)
	}
}

func TestServeRefusesToStartWithoutAGoodToken(t *testing.T) {
	dir := configWith(t, sessionsConfig)
	t.Setenv(serveTokenEnv, "")
	cases := map[string][]string{
		"no token":        {"remote", "serve"},
		"at least 32":     {"remote", "serve", "--token-file", tokenFile(t, "short", 0o600)},
		"chmod 600":       {"remote", "serve", "--token-file", tokenFile(t, serveTestToken, 0o644)},
		"the token file:": {"remote", "serve", "--token-file", filepath.Join(t.TempDir(), "missing")},
	}
	for want, args := range cases {
		_, err := execute(t, append([]string{"--config", dir}, args...)...)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v: got %v, want %q", args, err, want)
		}
	}
	t.Setenv(serveTokenEnv, "short")
	if _, err := execute(t, "--config", dir, "remote", "serve"); err == nil || !strings.Contains(err.Error(), "at least 32") {
		t.Fatalf("got %v", err)
	}
}

// serving starts `serve` on a free port and returns a caller for it.
func serving(t *testing.T, dir string, extra ...string) func(method, path, body string) (int, map[string]any) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(swap(&listen, func(string, string) (net.Listener, error) { return l, nil }))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(swap(&stopSignals, func(context.Context) (context.Context, context.CancelFunc) { return ctx, cancel }))

	cmd := NewRootCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(append([]string{"--config", dir, "remote", "serve", "--token-file", tokenFile(t, serveTestToken+"\n", 0o600)}, extra...))
	done := make(chan error, 1)
	go func() { done <- cmd.Execute() }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("serve ended with %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("serve did not stop")
		}
	})

	return func(method, path, body string) (int, map[string]any) {
		t.Helper()
		req, err := http.NewRequest(method, "http://"+l.Addr().String()+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+serveTestToken)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var got map[string]any
		if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
			t.Fatalf("%s %s answered no JSON: %v", method, path, err)
		}
		return res.StatusCode, got
	}
}

func TestServeAnswersTheConfigurationAndTheSessions(t *testing.T) {
	dir := configWith(t, sessionsConfig)
	dialByUser(t, map[string]remote.Client{
		"alice": fakeRemote{out: busySessionOutput},
		"bob":   fakeRemote{out: "@@NOW@@\n1000000\n"},
	}, nil)
	call := serving(t, dir)

	code, body := call("GET", "/v1/machines", "")
	machines, _ := body["machines"].([]any)
	if code != 200 || len(machines) != 1 || machines[0].(map[string]any)["name"] != "main" {
		t.Fatalf("machines: %d %v", code, body)
	}
	code, body = call("GET", "/v1/workspaces", "")
	if ws, _ := body["workspaces"].([]any); code != 200 || len(ws) != 2 {
		t.Fatalf("workspaces: %d %v", code, body)
	}
	code, body = call("GET", "/v1/sessions?workspace=alice", "")
	ws, _ := body["workspaces"].([]any)
	if code != 200 || len(ws) != 1 {
		t.Fatalf("sessions: %d %v", code, body)
	}
	found, _ := ws[0].(map[string]any)["sessions"].([]any)
	if len(found) != 1 || found[0].(map[string]any)["name"] != "checkout" {
		t.Fatalf("sessions: %v", body)
	}
}

func TestServeDrivesASessionInAWorkspace(t *testing.T) {
	dir := configWith(t, sessionsConfig)
	scripts := scripted(t, "alice", "$ claude\n", nil)
	call := serving(t, dir)

	if code, body := call("POST", "/v1/workspaces/alice/sessions", `{"name":"checkout","command":"claude"}`); code != 201 {
		t.Fatalf("create: %d %v", code, body)
	}
	if code, body := call("POST", "/v1/workspaces/alice/sessions/checkout/input", `{"text":"fix the test"}`); code != 200 {
		t.Fatalf("input: %d %v", code, body)
	}
	code, body := call("GET", "/v1/workspaces/alice/sessions/checkout/screen", "")
	if code != 200 || body["screen"] != "$ claude" {
		t.Fatalf("screen: %d %v", code, body)
	}
	if code, body := call("DELETE", "/v1/workspaces/alice/sessions/checkout", ""); code != 200 {
		t.Fatalf("kill: %d %v", code, body)
	}
	all := strings.Join(*scripts, "\n---\n")
	for _, want := range []string{"new-session -d -s 'checkout'", "-l -- 'fix the test'", "capture-pane", "kill-session -t '=checkout'"} {
		if !strings.Contains(all, want) {
			t.Fatalf("no %q in:\n%s", want, all)
		}
	}
}

func TestServeSaysWhatIsNotInTheConfiguration(t *testing.T) {
	dir := configWith(t, sessionsConfig)
	dialByUser(t, nil, nil)
	call := serving(t, dir)

	for _, c := range [][3]string{
		{"DELETE", "/v1/workspaces/carol/sessions/checkout", ""},
		{"POST", "/v1/workspaces/carol/sessions", `{"name":"a"}`},
		{"GET", "/v1/machines/other/stats", ""},
	} {
		code, body := call(c[0], c[1], c[2])
		e, _ := body["error"].(map[string]any)
		if code != 404 || e["kind"] != "not-configured" {
			t.Fatalf("%s %s: %d %v", c[0], c[1], code, body)
		}
	}
	code, body := call("POST", "/v1/workspaces/alice/sessions", `{"name":"a b"}`)
	if e, _ := body["error"].(map[string]any); code != 400 || e["kind"] != "bad-name" {
		t.Fatalf("bad name: %d %v", code, body)
	}
}

func TestServeReadsTheConfigurationAgainOnEachCall(t *testing.T) {
	dir := configWith(t, sessionsConfig)
	call := serving(t, dir)
	if _, body := call("GET", "/v1/workspaces", ""); len(body["workspaces"].([]any)) != 2 {
		t.Fatalf("got %v", body)
	}
	more := sessionsConfig + "  - name: carol\n    machine: main\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte(more), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, body := call("GET", "/v1/workspaces", ""); len(body["workspaces"].([]any)) != 3 {
		t.Fatalf("the new workspace was not seen: %v", body)
	}
}

func TestServeAnswersOnlyTheAllowedLogin(t *testing.T) {
	call := serving(t, configWith(t, sessionsConfig), "--allow-login", "alice@example.com")
	if code, _ := call("GET", "/v1/machines", ""); code != 403 {
		t.Fatalf("a call with no tailnet login got %d", code)
	}
}
