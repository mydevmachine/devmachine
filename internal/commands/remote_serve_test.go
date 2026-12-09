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

	"github.com/mydevmachine/devmachine/internal/config"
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
	for _, want := range []string{"new-session -d -s 'checkout'", "printf %s 'fix the test' |", "capture-pane", "kill-session -t '=checkout'"} {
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

// gateRemote records the command a gated key asked for.
type gateRemote struct {
	fakeRemote
	asked *[]string
}

func (g gateRemote) Run(_ context.Context, command string) (string, error) {
	*g.asked = append(*g.asked, command)
	return g.out, g.err
}

func (g gateRemote) RunInput(_ context.Context, command string, stdin io.Reader) (string, error) {
	b, _ := io.ReadAll(stdin)
	*g.asked = append(*g.asked, command+" <"+string(b)+">")
	return "", g.err
}

func TestServeWithAGateAsksOnlyForTheGatesCommandsWithItsOwnKey(t *testing.T) {
	dir := configWith(t, "machines:\n  - name: main\n    hosts: [203.0.113.10]\n    key: /keys/the-person\n"+
		"workspaces:\n  - name: alice\n    machine: main\n")
	asked := &[]string{}
	var keys []string
	stub := func(_ context.Context, m config.Machine, _ string) (remote.Client, string, error) {
		keys = append(keys, m.Key+"|"+m.AgentKey+"|"+m.AgentKeyFile)
		return gateRemote{fakeRemote{out: "@@NOW@@\n1000000\n"}, asked}, "203.0.113.10", nil
	}
	t.Cleanup(swap(&dial, stub))
	t.Cleanup(swap(&dialMux, stub))
	call := serving(t, dir, "--gate", "--identity", "/keys/the-remote")

	if code, body := call("GET", "/v1/sessions", ""); code != 200 {
		t.Fatalf("sessions: %d %v", code, body)
	}
	if code, body := call("POST", "/v1/workspaces/alice/sessions", `{"name":"web","directory":"~/dev","command":"claude"}`); code != 201 {
		t.Fatalf("create: %d %v", code, body)
	}
	if code, body := call("POST", "/v1/workspaces/alice/sessions/web/input", `{"text":"go"}`); code != 200 {
		t.Fatalf("input: %d %v", code, body)
	}
	call("GET", "/v1/workspaces/alice/sessions/web/screen?lines=20", "")
	call("DELETE", "/v1/workspaces/alice/sessions/web", "")

	want := []string{
		"devmachine-remote-gate 1 sessions",
		"devmachine-remote-gate 1 new web <~/dev\nclaude>",
		"devmachine-remote-gate 1 send web 1 <go>",
		"devmachine-remote-gate 1 screen web 20 <>",
		"devmachine-remote-gate 1 kill web <>",
	}
	if strings.Join(*asked, "\n") != strings.Join(want, "\n") {
		t.Fatalf("asked:\n%s\nwant:\n%s", strings.Join(*asked, "\n"), strings.Join(want, "\n"))
	}
	for _, k := range keys {
		if k != "/keys/the-remote||" {
			t.Fatalf("a login used %q, not the Remote's own key", k)
		}
	}

	code, body := call("GET", "/v1/machines/main/stats", "")
	if e, _ := body["error"].(map[string]any); code != 501 || e["kind"] != "unavailable" {
		t.Fatalf("stats through a gate: %d %v", code, body)
	}
	code, body = call("POST", "/v1/workspaces/alice/sessions", `{"name":"web","directory":"a\nb"}`)
	if e, _ := body["error"].(map[string]any); code != 400 || e["kind"] != "bad-request" {
		t.Fatalf("a folder with a line break: %d %v", code, body)
	}
}

func TestRemoteTokenMakesShowsOnceListsAndTakesAway(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sub", "tokens")
	out, err := execute(t, "--format", "json", "remote", "token", "add", "phone", "--token-file", file)
	if err != nil {
		t.Fatal(err, out)
	}
	var made struct{ Name, Token string }
	if err := json.Unmarshal([]byte(out), &made); err != nil || made.Name != "phone" || len(made.Token) != 64 {
		t.Fatalf("got %q (%v)", out, err)
	}
	if raw, _ := os.ReadFile(file); strings.Contains(string(raw), made.Token) {
		t.Fatal("the file keeps the token in the clear")
	}
	if _, err := execute(t, "remote", "token", "add", "phone", "--token-file", file); err == nil ||
		!strings.Contains(err.Error(), "already has a token") {
		t.Fatalf("got %v", err)
	}
	if out, err := execute(t, "remote", "token", "add", "agent", "--token-file", file); err != nil ||
		!strings.Contains(out, "only time the token for agent is shown") {
		t.Fatalf("got %q (%v)", out, err)
	}
	out, err = execute(t, "remote", "token", "list", "--token-file", file)
	if err != nil || out != "phone\nagent\n" {
		t.Fatalf("list: %q (%v)", out, err)
	}
	if out, err := execute(t, "remote", "token", "rm", "phone", "--token-file", file); err != nil ||
		!strings.Contains(out, "phone can no longer call") {
		t.Fatalf("rm: %q (%v)", out, err)
	}
	if _, err := execute(t, "remote", "token", "rm", "phone", "--token-file", file); err == nil {
		t.Fatal("a client was taken away twice")
	}
	if _, err := execute(t, "remote", "token", "list"); err == nil {
		t.Fatal("the token file was not asked for")
	}
}

func TestServeStartsWithNoConfigurationAndSaysSoOnEachCall(t *testing.T) {
	call := serving(t, t.TempDir())
	code, body := call("GET", "/v1/workspaces", "")
	if e, _ := body["error"].(map[string]any); code != 503 || e["kind"] != "no-configuration" {
		t.Fatalf("got %d %v", code, body)
	}
	if code, _ := call("GET", "/v1/health", ""); code != 200 {
		t.Fatalf("health: %d", code)
	}
}
