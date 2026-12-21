package commands

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/sentinel"
	"github.com/mydevmachine/devmachine/internal/serve"
	"github.com/mydevmachine/devmachine/internal/sessions"
	"github.com/mydevmachine/devmachine/internal/trust"
	"github.com/mydevmachine/devmachine/internal/upload"
)

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, _ := ed25519.GenerateKey(rand.Reader)
	s, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// verifiedWorld is a hub and the sentinel of machine main, which checks the
// asking device against the registry; alice is its principal.
type verifiedWorld struct {
	alice ssh.Signer
	hub   *httptest.Server
	reg   *hub.Registry
}

func newVerifiedWorld(t *testing.T, until time.Time) *verifiedWorld {
	t.Helper()
	return newVerifiedWorldOf(t, until, "")
}

// newVerifiedWorldOf is newVerifiedWorld with, when workspace is set, the
// sentinel of that workspace in place of the machine's: it runs as the
// workspace's account only.
func newVerifiedWorldOf(t *testing.T, until time.Time, workspace string) *verifiedWorld {
	t.Helper()
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	alice, sentinelKey, hubKey := newSigner(t), newSigner(t), newSigner(t)
	_, recovery, _ := ed25519.GenerateKey(rand.Reader)
	recoverySigner, _ := ssh.NewSignerFromKey(recovery)
	at := time.Now().Add(-time.Minute)
	g, anchor, err := trust.Genesis(trust.Device{Name: "alice", Role: auth.Principal, Key: trust.PublicLine(alice.PublicKey())}, alice, recoverySigner, at)
	if err != nil {
		t.Fatal(err)
	}
	store, err := trust.Open(t.TempDir(), anchor)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(g); err != nil {
		t.Fatal(err)
	}
	state, _ := store.State()
	trusted := trust.Device{Name: "main", Role: auth.Sentinel, Machine: "main", Key: trust.PublicLine(sentinelKey.PublicKey())}
	if workspace != "" {
		trusted.Name, trusted.Workspace = "main."+workspace, workspace
	}
	add, err := state.Write(trust.OpAdd, &trusted, "", alice, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(add); err != nil {
		t.Fatal(err)
	}

	cfg := t.TempDir()
	writeCommandFile(t, filepath.Join(cfg, "config.yml"), "machines:\n  - name: main\n    hosts: [203.0.113.10]\n"+
		"workspaces:\n  - name: web\n    machine: main\n    user: "+me.Username+"\n"+
		"  - name: api\n    machine: main\n    user: someone-else\n")
	reg := hub.NewRegistry(hub.NewBroker())
	reg.SetSigner(hubKey)
	srv := httptest.NewServer(serve.Handler(serveBackend{opts: &options{configDir: cfg}, via: reach{sentinels: reg}}, serve.Options{
		Clients: func() ([]serve.Client, error) { return nil, nil },
		Devices: store.AuthFile,
		Hub:     reg,
		Trust:   &serve.TrustOptions{Store: store, Readers: func() []ssh.PublicKey { return nil }},
		Version: "0.25.99",
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(reg.Close)

	check := sentinelVerify{Anchor: anchor, Accounts: []string{"web=" + me.Username}}
	if !until.IsZero() {
		check.Until = until.Format(time.RFC3339)
	}
	v, copyOf, err := check.verifier(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := adoptFrom(ctx, copyOf, srv.URL, sentinelKey); err != nil {
		t.Fatalf("the sentinel could not read the registry: %v", err)
	}
	ops := sentinel.Ops{Local: remote.Local(), Current: me.Username, Lock: sentinel.NewLock(t.TempDir()), Verify: v}
	if workspace != "" {
		ops.Only, ops.Workspace = me.Username, workspace
	}
	go func() {
		_ = sentinel.Run(ctx, sentinel.Options{
			Hub: srv.URL, Signer: sentinelKey, HubKey: hubKey.PublicKey(), Machine: "main",
			Version: "0.25.99", Handle: ops.Handle, Log: &bytes.Buffer{}, Verifies: verifies(copyOf),
		})
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !reg.Verifies("main", workspace) || !reg.Online("main") {
		if time.Now().After(deadline) {
			t.Fatal("the sentinel never said it verifies")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return &verifiedWorld{alice: alice, hub: srv, reg: reg}
}

func (w *verifiedWorld) post(t *testing.T, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, w.hub.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if err := auth.Sign(req, w.alice, []byte(body), time.Now()); err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, buf.String()
}

func TestAPrincipalsCommandRunsThroughASentinelThatChecksIt(t *testing.T) {
	w := newVerifiedWorld(t, time.Time{})
	code, body := w.post(t, "/v1/workspaces/web/run", `{"command":"echo checked-by-the-sentinel"}`)
	if code != http.StatusOK || !strings.Contains(body, "checked-by-the-sentinel") {
		t.Fatalf("%d %s", code, body)
	}
	var r sessions.ExecResult
	_ = json.Unmarshal([]byte(body), &r)
	if r.ExitCode != 0 {
		t.Fatalf("exit %d: %s", r.ExitCode, body)
	}
}

func TestAHubCannotRunAChangeOfItsOwn(t *testing.T) {
	w := newVerifiedWorld(t, time.Time{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := w.reg.Call(ctx, "main", hub.Request{Op: sentinel.OpExec, User: "root", Args: map[string]any{"command": "id"}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.OK || resp.Kind != sentinel.KindForbidden {
		t.Fatalf("the hub's own exec ran: %+v", resp)
	}
}

func TestTheHubsOwnCommandsStopOnTheCutOverDate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	before := newVerifiedWorld(t, time.Now().Add(time.Hour))
	resp, err := before.reg.Call(ctx, "main", hub.Request{Op: sentinel.OpRun, Args: map[string]any{"command": "true"}})
	if err != nil || !resp.OK {
		t.Fatalf("run before the date: %v %+v", err, resp)
	}
	after := newVerifiedWorld(t, time.Now().Add(-time.Hour))
	resp, err = after.reg.Call(ctx, "main", hub.Request{Op: sentinel.OpRun, Args: map[string]any{"command": "true"}})
	if err != nil || resp.OK || resp.Kind != sentinel.KindForbidden {
		t.Fatalf("run after the date: %v %+v", err, resp)
	}
	code, body := after.post(t, "/v1/workspaces/web/run", `{"command":"echo still-works"}`)
	if code != http.StatusOK || !strings.Contains(body, "still-works") {
		t.Fatalf("a principal's command after the date: %d %s", code, body)
	}
}

func TestAPrincipalsFileIsKeptByASentinelThatChecksItsHash(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	w := newVerifiedWorld(t, time.Time{})
	body := "notes for the build\n"
	sum := sha256.Sum256([]byte(body))
	req, _ := http.NewRequest(http.MethodPost, w.hub.URL+"/v1/workspaces/web/files?name=notes.txt", strings.NewReader(body))
	if err := auth.Sign(req, w.alice, []byte(body), time.Now()); err != nil {
		t.Fatal(err)
	}
	req.Header.Set(auth.BodyHashHeader, hex.EncodeToString(sum[:]))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var saved struct {
		Path string `json:"path"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&saved)
	if resp.StatusCode != http.StatusCreated || saved.Path == "" {
		t.Fatalf("%d %+v", resp.StatusCode, saved)
	}
	got, err := os.ReadFile(filepath.Join(home, strings.TrimPrefix(saved.Path, "~/")))
	if err != nil {
		matches, _ := filepath.Glob(filepath.Join(home, upload.DefaultDir, "*"))
		if len(matches) != 1 {
			t.Fatalf("the file is not in the uploads folder: %v (%s)", err, saved.Path)
		}
		got, _ = os.ReadFile(matches[0])
	}
	if string(got) != body {
		t.Fatalf("kept %q", got)
	}
}

func TestTheSentinelServiceCarriesTheCheckOnlyFromADeviceWithAnAnchor(t *testing.T) {
	state := t.TempDir()
	t.Setenv(device.EnvVar, state)
	cfg := config.Config{
		Machines:   []config.Machine{{Name: "main"}, {Name: "lab"}},
		Workspaces: []config.Workspace{{Name: "web", Machine: "main"}, {Name: "api", Machine: "main", User: "svc"}, {Name: "toy", Machine: "lab"}},
	}
	check, err := deployCheck(cfg, "main", "")
	if err != nil || check.on() || check.args() != nil {
		t.Fatalf("a device with no anchor turned the check on: %+v %v", check, err)
	}
	if _, err := deployCheck(cfg, "main", "2027-02-01T00:00:00Z"); err == nil {
		t.Fatal("a cut-over date was taken without a registry")
	}
	g, anchor := genesisFor(t)
	writeCommandFile(t, filepath.Join(state, anchorFileName), anchor+"\n")
	if _, err := deployCheck(cfg, "main", ""); err == nil || !strings.Contains(err.Error(), "holds none of its entries") {
		t.Fatalf("a device with an anchor and no entries deployed: %v", err)
	}
	store, _ := trust.Open(state, anchor)
	if err := store.Append(g); err != nil {
		t.Fatal(err)
	}
	check, err = deployCheck(cfg, "main", "2027-02-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--trust-anchor", anchor, "--account", "api=svc", "--account", "web=web", "--hub-commands-until", "2027-02-01T00:00:00Z", "--trust-head", "1:" + anchor}
	if strings.Join(check.args(), " ") != strings.Join(want, " ") {
		t.Fatalf("args %v", check.args())
	}
	key := trust.PublicLine(newSigner(t).PublicKey())
	targets := []hubTarget{{URL: "http://100.64.0.1:7533", Key: key}}
	unit, err := installScript("linux", targets, check.args())
	if err != nil || !strings.Contains(unit, "--trust-anchor "+anchor+" --account api=svc") {
		t.Fatalf("unit: %v\n%s", err, unit)
	}
	plist, err := installScript("darwin", targets, check.args())
	if err != nil || !strings.Contains(plist, "<string>--account</string><string>web=web</string>") {
		t.Fatalf("plist: %v\n%s", err, plist)
	}
	head := "2:" + strings.Repeat("cd", 32)
	withHead := sentinelVerify{Anchor: anchor, Head: head}
	if unit, err := installScript("linux", targets, withHead.args()); err != nil || !strings.Contains(unit, "--trust-head "+head) {
		t.Fatalf("the unit does not carry the head: %v\n%s", err, unit)
	}
	if _, err := (sentinelVerify{Anchor: anchor, Head: "2:nope"}).parse(); err == nil {
		t.Fatal("a head that is not seq:hash was taken")
	}
	if _, err := installScript("linux", targets, []string{"--account", "web=web; rm -rf /"}); err == nil {
		t.Fatal("an argument with a space went into the unit")
	}
	if _, err := (sentinelVerify{Anchor: anchor, Accounts: []string{"web=../root"}}).parse(); err == nil {
		t.Fatal("an account that is not a name was taken")
	}
}

func TestAWorkspacesOwnSentinelRunsItsCommandsAndNoOtherWorkspaces(t *testing.T) {
	w := newVerifiedWorldOf(t, time.Time{}, "web")
	code, body := w.post(t, "/v1/workspaces/web/run", `{"command":"echo by-webs-own-sentinel"}`)
	if code != http.StatusOK || !strings.Contains(body, "by-webs-own-sentinel") {
		t.Fatalf("%d %s", code, body)
	}
	code, body = w.post(t, "/v1/workspaces/api/run", `{"command":"id"}`)
	if code == http.StatusOK {
		t.Fatalf("api's command ran through web's sentinel: %s", body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := w.reg.Call(ctx, "main", hub.Request{Op: "run", Workspace: "web", User: "root", Args: map[string]any{"command": "id"}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.OK || resp.Kind != sentinel.KindForbidden {
		t.Fatalf("web's sentinel ran a command as root: %+v", resp)
	}
	if _, err := w.reg.Call(ctx, "main", hub.Request{Op: "stats"}); err == nil {
		t.Fatal("a request for the machine went to web's sentinel")
	}
}

func TestAWorkspaceSentinelsServiceRunsAsItsAccount(t *testing.T) {
	targets := []hubTarget{{URL: "http://100.64.0.1:7533", Key: trust.PublicLine(newSigner(t).PublicKey())}}
	svc := workspaceService("web", "alice", "/home/alice")
	unit, err := installScriptFor("linux", svc, targets, []string{"--machine", "main"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"User=alice\n", "Environment=" + device.EnvVar + "=/home/alice/.devmachine-sentinel\n",
		"/etc/systemd/system/devmachine-sentinel-web.service", "systemctl restart devmachine-sentinel-web", "sudo -n -H -u 'alice' mkdir -p", "--machine main"} {
		if !strings.Contains(unit, want) {
			t.Fatalf("the unit lacks %q:\n%s", want, unit)
		}
	}
	plist, err := installScriptFor("darwin", workspaceService("web", "alice", "/Users/alice"), targets, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<key>UserName</key><string>alice</string>", "sh.mydevmachine.sentinel.web",
		"/Users/alice/.devmachine-sentinel", "/Library/LaunchDaemons/sh.mydevmachine.sentinel.web.plist"} {
		if !strings.Contains(plist, want) {
			t.Fatalf("the plist lacks %q:\n%s", want, plist)
		}
	}
	if _, err := installScriptFor("linux", workspaceService("web", "al;ice", "/home/x"), targets, nil); err == nil {
		t.Fatal("an account that is not one went in the unit")
	}
	if _, err := installScriptFor("linux", workspaceService("web", "alice", "/home/a lice"), targets, nil); err == nil {
		t.Fatal("a home with a space went in the unit")
	}
}

func TestASentinelDeployPinsTheRegistryHeadThisDeviceVerified(t *testing.T) {
	state := t.TempDir()
	t.Setenv(device.EnvVar, state)
	g, anchor := genesisFor(t)
	writeCommandFile(t, filepath.Join(state, anchorFileName), anchor+"\n")
	store, _ := trust.Open(state, anchor)
	if err := store.Append(g); err != nil {
		t.Fatal(err)
	}
	check, err := deployCheck(config.Config{Machines: []config.Machine{{Name: "main"}}}, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if check.Head != "1:"+anchor {
		t.Fatalf("the sentinel is pinned to %q", check.Head)
	}
}

func genesisFor(t *testing.T) (trust.Entry, string) {
	t.Helper()
	me := newSigner(t)
	recovery, _, err := trust.NewRecovery()
	if err != nil {
		t.Fatal(err)
	}
	g, anchor, err := trust.Genesis(trust.Device{Name: "mac", Role: auth.Principal, Key: trust.PublicLine(me.PublicKey())}, me, recovery, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return g, anchor
}

func TestASentinelIsNotInstalledForAPublicAddressOverPlainHTTP(t *testing.T) {
	for _, ok := range []string{"http://127.0.0.1:7533", "http://100.64.0.1:7533", "http://10.0.0.2:7533", "http://hub.example.com:7533", "https://203.0.113.7:7533"} {
		if err := checkPlainHTTP(ok); err != nil {
			t.Fatalf("%s was refused: %v", ok, err)
		}
	}
	if err := checkPlainHTTP("http://203.0.113.7:7533"); err == nil || !strings.Contains(err.Error(), "public address") {
		t.Fatalf("a public address over http was taken: %v", err)
	}
	for _, bad := range []string{"http://3405803783:7533", "http://0xcb.0.0x71.7:7533", "http://[2001:db8::1%25eth0]:7533", "http://[::ffff:203.0.113.7]:7533"} {
		if err := checkPlainHTTP(bad); err == nil {
			t.Fatalf("%s was taken", bad)
		}
	}
	key := trust.PublicLine(newSigner(t).PublicKey())
	if _, err := installScript("linux", []hubTarget{{URL: "http://203.0.113.7:7533", Key: key}}, nil); err == nil {
		t.Fatal("a service was written for a public address over http")
	}
	if _, err := pairHubs([]string{"http://203.0.113.7:7533"}, []string{key}); err != nil {
		t.Fatalf("a sentinel already running for one would stop: %v", err)
	}
}

func TestTheCutOverNoteSaysWhetherTheHubsCommandsStillRun(t *testing.T) {
	at := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	if got := cutOverNote("2026-01-01T00:00:00Z", at); got != "the hub's own commands stopped running at 2026-01-01T00:00:00Z" {
		t.Fatalf("past: %q", got)
	}
	if got := cutOverNote("2027-01-01T00:00:00Z", at); got != "the hub's own commands run until 2027-01-01T00:00:00Z" {
		t.Fatalf("future: %q", got)
	}
}

func TestASentinelWhoseCopyDoesNotVerifyAsksAgainSoon(t *testing.T) {
	alice := newSigner(t)
	_, recovery, _ := ed25519.GenerateKey(rand.Reader)
	recoverySigner, _ := ssh.NewSignerFromKey(recovery)
	_, anchor, err := trust.Genesis(trust.Device{Name: "alice", Role: auth.Principal, Key: trust.PublicLine(alice.PublicKey())},
		alice, recoverySigner, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	store, err := trust.Open(t.TempDir(), anchor)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "not yet", http.StatusUnauthorized)
	}))
	defer srv.Close()
	old := registryRetry
	registryRetry = 10 * time.Millisecond
	defer func() { registryRetry = old }()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var log bytes.Buffer
	syncRegistry(ctx, store, []hubTarget{{URL: srv.URL}}, newSigner(t), &log)
	if n := strings.Count(log.String(), "reading the trust registry"); n != 1 {
		t.Fatalf("the same error was logged %d times; want once:\n%s", n, log.String())
	}
	// 10ms doubling: asks at 0, 20, 60, 140 and 300ms at most.
	if n := calls.Load(); n < 3 || n > 6 {
		t.Fatalf("an unverified copy asked %d times in 300ms; want it to ask again soon, backing off", n)
	}
}

func TestPastTheCutOverTheHubReadsAScreenOnlyForTheDeviceThatAsked(t *testing.T) {
	w := newVerifiedWorld(t, time.Now().Add(-time.Hour))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := w.reg.Call(ctx, "main", hub.Request{Op: sentinel.OpSessionsScreen, Workspace: "web",
		Args: map[string]any{"name": "build", "lines": 0}})
	if err != nil || resp.OK || resp.Kind != sentinel.KindForbidden {
		t.Fatalf("the hub read a screen on its own word: %v %+v", err, resp)
	}
	req, _ := http.NewRequest(http.MethodGet, w.hub.URL+"/v1/workspaces/web/sessions/no-such-session/screen", nil)
	if err := auth.Sign(req, w.alice, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(got.Body)
	// The sentinel took the device's signature and asked tmux, which knows no
	// such session: anything but a refusal of the device.
	if got.StatusCode == http.StatusForbidden || strings.Contains(buf.String(), `"forbidden"`) ||
		strings.Contains(buf.String(), "screen is read only") {
		t.Fatalf("the device's own screen read was refused: %d %s", got.StatusCode, buf.String())
	}
}
