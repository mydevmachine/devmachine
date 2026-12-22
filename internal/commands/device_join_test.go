package commands

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/sessions"
)

// joinFixture is a repository as `device join` would clone it, and a hub that
// trusts every device, standing in for one that took the push.
func joinFixture(t *testing.T, keyPath string) (repoBody string, hubURL string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/health" {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return `machines:
  - name: main
    hosts: [203.0.113.10]
    key: ` + keyPath + `
  - name: office
    hosts: [203.0.113.11]
    agent_key: ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl office
workspaces:
  - name: alice
    machine: main
  - name: bob
    machine: main
  - name: carol
    machine: office
`, srv.URL
}

type hubRunCall struct{ hub, workspace, command string }

func stubJoin(t *testing.T, body string) *[]hubRunCall {
	t.Helper()
	t.Setenv(device.EnvVar, t.TempDir())
	t.Cleanup(swap(&gitClone, func(_ context.Context, _ string, dir string) error {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "config.yml"), []byte(body), 0o600)
	}))
	calls := &[]hubRunCall{}
	t.Cleanup(swap(&hubRun, func(_ context.Context, hub, workspace, command string) (sessions.ExecResult, error) {
		*calls = append(*calls, hubRunCall{hub, workspace, command})
		return sessions.ExecResult{}, nil
	}))
	return calls
}

func TestDeviceJoinBringsANewComputerInAndAuthorizesItsOwnKey(t *testing.T) {
	body, hub := joinFixture(t, "/home/someone-else/.config/devmachine/keys/main")
	calls := stubJoin(t, body)
	dir := filepath.Join(t.TempDir(), "devmachine")

	out, err := execute(t, "--config", dir, "device", "join", "git@example.com:me/network.git",
		"--name", "new-laptop", "--none", "--hub", hub)
	if err != nil {
		t.Fatalf("join returned %v\n%s", err, out)
	}

	public, err := os.ReadFile(filepath.Join(dir, "keys", "main.pub"))
	if err != nil {
		t.Fatalf("no key was made for main in this configuration's keys folder: %v\n%s", err, out)
	}
	if len(*calls) != 2 || (*calls)[0].workspace != "alice" || (*calls)[1].workspace != "bob" {
		t.Fatalf("it asked the hub for %+v, want alice and bob on main only", *calls)
	}
	if (*calls)[0].hub != hub || !strings.Contains((*calls)[0].command, strings.TrimSpace(string(public))) {
		t.Fatalf("the hub was not asked to authorize this computer's key: %+v", (*calls)[0])
	}
	f, err := auth.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	trusted := false
	for _, d := range f.Devices {
		trusted = trusted || (d.Name == "new-laptop" && d.Role == auth.Principal)
	}
	if !trusted {
		t.Fatalf("this computer is not trusted as a principal: %+v", f)
	}
	for _, want := range []string{"office logs in with a key the SSH agent holds", "devmachine run --machine main --",
		"devmachine secrets list"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the report lacks %q:\n%s", want, out)
		}
	}

	// The configuration still names the other computer's path, and this one
	// finds its own key in its place.
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := cfg.Machine("main")
	if m.Key != "/home/someone-else/.config/devmachine/keys/main" || m.KeyPath() != filepath.Join(dir, "keys", "main") {
		t.Fatalf("key %q resolves to %q", m.Key, m.KeyPath())
	}
}

func TestDeviceJoinAgainLeavesAKeyItAlreadyHas(t *testing.T) {
	body, hub := joinFixture(t, "/home/someone-else/.config/devmachine/keys/main")
	calls := stubJoin(t, body)
	dir := filepath.Join(t.TempDir(), "devmachine")

	if out, err := execute(t, "--config", dir, "device", "join", "repo", "--none", "--hub", hub); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	first, err := os.ReadFile(filepath.Join(dir, "keys", "main.pub"))
	if err != nil {
		t.Fatal(err)
	}
	*calls = nil
	out, err := execute(t, "--config", dir, "device", "join", "repo", "--none", "--hub", hub)
	if err != nil {
		t.Fatalf("a second join failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "main: this computer already has its key") || len(*calls) != 2 ||
		!strings.Contains((*calls)[0].command, strings.TrimSpace(string(first))) {
		t.Fatalf("a second join should keep the key and authorize it again: %+v\n%s", *calls, out)
	}
}

func TestDeviceJoinRefusesWhatItCannotDo(t *testing.T) {
	stubJoin(t, "machines: []\n")
	notEmpty := t.TempDir()
	writeText(t, filepath.Join(notEmpty, "notes.txt"), "mine")

	for name, args := range map[string][]string{
		"self and none":       {"--config", t.TempDir() + "/x", "device", "join", "repo", "--self", "main", "--none"},
		"a machine's link":    {"--config", t.TempDir() + "/x", "device", "join", "repo", "--link", "devmachine://pair?hub=http://100.64.0.1:7533&key=SHA256:x&t=tk&c=sc&as=machine"},
		"a folder of another": {"--config", notEmpty, "device", "join", "repo"},
	} {
		if _, err := execute(t, args...); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if body, _ := os.ReadFile(filepath.Join(notEmpty, "notes.txt")); string(body) != "mine" {
		t.Fatal("it touched a folder that was not a configuration")
	}
}

func TestTheAuthorizeCommandAddsTheKeyOnceAndPrivately(t *testing.T) {
	home := t.TempDir()
	key := "ssh-ed25519 AAAAexample it's-mine"
	for range 2 {
		cmd := exec.Command("sh", "-c", authorizeKeyCommand(key))
		cmd.Env = append(os.Environ(), "HOME="+home)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	body, err := os.ReadFile(filepath.Join(home, ".ssh", "authorized_keys"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != key+"\n" {
		t.Fatalf("authorized_keys = %q", body)
	}
	if info, _ := os.Stat(filepath.Join(home, ".ssh")); info.Mode().Perm() != 0o700 {
		t.Fatalf(".ssh is %v", info.Mode().Perm())
	}
}

func TestDeviceJoinFailsWhenAWorkspaceDoesNotAuthorizeTheKey(t *testing.T) {
	body, hub := joinFixture(t, "/home/someone-else/.config/devmachine/keys/main")
	stubJoin(t, body)
	t.Cleanup(swap(&hubRun, func(_ context.Context, _, workspace, _ string) (sessions.ExecResult, error) {
		if workspace == "bob" {
			return sessions.ExecResult{ExitCode: 1, Output: "read-only home"}, nil
		}
		return sessions.ExecResult{}, nil
	}))
	dir := filepath.Join(t.TempDir(), "devmachine")

	out, err := execute(t, "--config", dir, "device", "join", "repo", "--none", "--hub", hub)
	if err == nil || !strings.Contains(err.Error(), "1 workspace(s)") || !strings.Contains(out, "bob: not authorized") {
		t.Fatalf("a refused authorization was reported as success: %v\n%s", err, out)
	}
}

func TestDeviceJoinWithNoHubSaysNothingWasAuthorized(t *testing.T) {
	body, _ := joinFixture(t, "/home/someone-else/.config/devmachine/keys/main")
	calls := stubJoin(t, body)
	dir := filepath.Join(t.TempDir(), "devmachine")

	out, err := execute(t, "--config", dir, "device", "join", "repo", "--none")
	if err == nil || len(*calls) != 0 || !strings.Contains(out, "no hub to ask") {
		t.Fatalf("no hub, yet: %v %+v\n%s", err, *calls, out)
	}
}

func TestATrustedSentinelKeyIsNotAPrincipal(t *testing.T) {
	t.Setenv(device.EnvVar, t.TempDir())
	dir := t.TempDir()
	stateDir, _ := device.Dir()
	line, err := device.PublicKey(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.Write(dir, auth.File{Format: 1, Devices: []auth.Device{{Name: "box", Role: auth.Sentinel, Key: line}}}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := alreadyTrusted(dir); ok {
		t.Fatal("a sentinel's entry counted as this device being a principal")
	}
}
