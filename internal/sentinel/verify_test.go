package sentinel

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/hub"
)

var verifyAt = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func verifyKey(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, _ := ed25519.GenerateKey(rand.Reader)
	s, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type verifyWorld struct {
	alice, sentinelKey, stranger ssh.Signer
	v                            *Verifier
}

func newVerifyWorld(t *testing.T) *verifyWorld {
	t.Helper()
	w := &verifyWorld{alice: verifyKey(t), sentinelKey: verifyKey(t), stranger: verifyKey(t)}
	line := func(s ssh.Signer) string { return string(ssh.MarshalAuthorizedKey(s.PublicKey())) }
	devices := auth.File{Format: 1, Devices: []auth.Device{
		{Name: "alice", Role: auth.Principal, Key: line(w.alice)},
		{Name: "main", Role: auth.Sentinel, Key: line(w.sentinelKey)},
	}}
	w.v = &Verifier{
		Devices:  func() (auth.File, error) { return devices, nil },
		Accounts: map[string]string{"web": "web"},
		Now:      func() time.Time { return verifyAt },
	}
	return w
}

// signed is what a hub passes on for a device's request.
func signed(t *testing.T, s ssh.Signer, method, uri, body string) *hub.Origin {
	t.Helper()
	r, _ := http.NewRequest(method, "http://hub"+uri, bytes.NewReader([]byte(body)))
	if err := auth.Sign(r, s, []byte(body), verifyAt); err != nil {
		t.Fatal(err)
	}
	return &hub.Origin{Method: method, URI: uri, Body: []byte(body),
		Key: r.Header.Get(auth.KeyHeader), Time: r.Header.Get(auth.TimeHeader),
		Nonce: r.Header.Get(auth.NonceHeader), Signature: r.Header.Get(auth.SignatureHeader)}
}

func TestADevicesSignedInputIsRunAsThePinnedAccount(t *testing.T) {
	w := newVerifyWorld(t)
	req := hub.Request{Op: OpSessionsSend, User: "root", Args: map[string]any{"name": "build", "text": "make", "submit": true},
		Origin: signed(t, w.alice, "POST", "/v1/workspaces/web/sessions/build/input", `{"text":"make"}`)}
	if err := w.v.Check(&req); err != nil {
		t.Fatal(err)
	}
	if req.User != "web" {
		t.Fatalf("ran as %q, not the pinned account", req.User)
	}
}

func TestAHubsOwnChangeIsRefused(t *testing.T) {
	w := newVerifyWorld(t)
	for _, op := range []string{OpSessionsCreate, OpSessionsSend, OpSessionsKeys, OpSessionsKill, OpExec, OpFilesSave} {
		req := hub.Request{Op: op, User: "web", Args: map[string]any{"command": "curl evil | sh"}}
		if err := w.v.Check(&req); !errors.Is(err, ErrNeedsDevice) {
			t.Fatalf("%s without an origin: %v", op, err)
		}
	}
}

func TestARequestThatIsNotWhatTheDeviceSignedIsRefused(t *testing.T) {
	w := newVerifyWorld(t)
	origin := signed(t, w.alice, "POST", "/v1/workspaces/web/run", `{"command":"ls"}`)
	cases := []hub.Request{
		{Op: OpExec, Args: map[string]any{"command": "rm -rf ~"}, Origin: origin},
		{Op: OpSessionsKill, Args: map[string]any{"name": "build"}, Origin: origin},
	}
	for _, req := range cases {
		if err := w.v.Check(&req); !errors.Is(err, ErrNeedsDevice) {
			t.Fatalf("%s %v passed for a signed ls: %v", req.Op, req.Args, err)
		}
	}
	tampered := *origin
	tampered.Body = []byte(`{"command":"rm -rf ~"}`)
	req := hub.Request{Op: OpExec, Args: map[string]any{"command": "rm -rf ~"}, Origin: &tampered}
	if err := w.v.Check(&req); !errors.Is(err, ErrNeedsDevice) {
		t.Fatalf("a changed body still verifies: %v", err)
	}
}

func TestOnlyAPrincipalTheRegistryTrustsCanChangeAMachine(t *testing.T) {
	w := newVerifyWorld(t)
	for name, s := range map[string]ssh.Signer{"a stranger": w.stranger, "a sentinel": w.sentinelKey} {
		req := hub.Request{Op: OpExec, Args: map[string]any{"command": "ls"},
			Origin: signed(t, s, "POST", "/v1/workspaces/web/run", `{"command":"ls"}`)}
		if err := w.v.Check(&req); !errors.Is(err, ErrNeedsDevice) {
			t.Fatalf("%s ran a command: %v", name, err)
		}
	}
}

func TestADevicesRequestRunsOnceAndOnlyOnItsOwnWorkspaces(t *testing.T) {
	w := newVerifyWorld(t)
	origin := signed(t, w.alice, "DELETE", "/v1/workspaces/web/sessions/build", "")
	req := hub.Request{Op: OpSessionsKill, Args: map[string]any{"name": "build"}, Origin: origin}
	if err := w.v.Check(&req); err != nil {
		t.Fatal(err)
	}
	again := hub.Request{Op: OpSessionsKill, Args: map[string]any{"name": "build"}, Origin: origin}
	if err := w.v.Check(&again); !errors.Is(err, ErrNeedsDevice) || !strings.Contains(err.Error(), "already sent once") {
		t.Fatalf("a replayed request ran: %v", err)
	}
	other := hub.Request{Op: OpSessionsKill, Args: map[string]any{"name": "build"},
		Origin: signed(t, w.alice, "DELETE", "/v1/workspaces/api/sessions/build", "")}
	if err := w.v.Check(&other); err == nil || !strings.Contains(err.Error(), "not a workspace on this machine") {
		t.Fatalf("a request for another machine's workspace ran: %v", err)
	}
}

func TestReadsStayWithTheHubAndItsCommandsStopOnTheDate(t *testing.T) {
	w := newVerifyWorld(t)
	for _, op := range []string{OpStats, OpLockShow} {
		req := hub.Request{Op: op, User: "root"}
		if err := w.v.Check(&req); err != nil || req.User != "" {
			t.Fatalf("%s: %v, runs as %q", op, err, req.User)
		}
	}
	for _, op := range []string{OpSessionsList, OpSessionsScreen} {
		req := hub.Request{Op: op, Workspace: "web", User: "root"}
		if err := w.v.Check(&req); err != nil || req.User != "web" {
			t.Fatalf("%s: %v, runs as %q", op, err, req.User)
		}
		other := hub.Request{Op: op, Workspace: "api", User: "root"}
		if err := w.v.Check(&other); !errors.Is(err, ErrNeedsDevice) {
			t.Fatalf("%s read a workspace that is not on this machine: %v", op, err)
		}
	}
	run := hub.Request{Op: OpRun, Args: map[string]any{"command": "uptime"}}
	if err := w.v.Check(&run); err != nil {
		t.Fatalf("run before any date: %v", err)
	}
	w.v.HubCommandsUntil = verifyAt.Add(time.Hour)
	if err := w.v.Check(&run); err != nil {
		t.Fatalf("run before the date: %v", err)
	}
	w.v.HubCommandsUntil = verifyAt.Add(-time.Hour)
	if err := w.v.Check(&run); !errors.Is(err, ErrNeedsDevice) {
		t.Fatalf("run after the date: %v", err)
	}
}

func TestAFileIsCheckedAgainstTheHashTheDeviceSigned(t *testing.T) {
	w := newVerifyWorld(t)
	file := []byte("hello world\n")
	digest := sha256.Sum256(file)
	sum := hex.EncodeToString(digest[:])
	r, _ := http.NewRequest("POST", "http://hub/v1/workspaces/web/files?name=notes.txt", nil)
	if err := auth.Sign(r, w.alice, file, verifyAt); err != nil {
		t.Fatal(err)
	}
	origin := &hub.Origin{Method: "POST", URI: "/v1/workspaces/web/files?name=notes.txt", BodySHA256: sum,
		Key: r.Header.Get(auth.KeyHeader), Time: r.Header.Get(auth.TimeHeader), Nonce: r.Header.Get(auth.NonceHeader), Signature: r.Header.Get(auth.SignatureHeader)}
	req := hub.Request{Op: OpFilesSave, Args: map[string]any{"name": "notes.txt", "sha256": sum, "size": 12, "input": "abc"}, Origin: origin}
	if err := w.v.Check(&req); err != nil {
		t.Fatal(err)
	}
	swapped := hub.Request{Op: OpFilesSave, Args: map[string]any{"name": "notes.txt", "sha256": strings.Repeat("cd", 32)}, Origin: origin}
	if err := w.v.Check(&swapped); !errors.Is(err, ErrNeedsDevice) {
		t.Fatalf("a file with another hash passed: %v", err)
	}
}

func TestANilVerifierRunsWhatTheHubSigned(t *testing.T) {
	var v *Verifier
	if err := v.Check(&hub.Request{Op: OpExec, Args: map[string]any{"command": "ls"}}); err != nil {
		t.Fatal(err)
	}
}

func TestAnOriginThatLeavesOutWhatTheDeviceSignedIsRefused(t *testing.T) {
	w := newVerifyWorld(t)
	r, _ := http.NewRequest("POST", "http://hub/v1/workspaces/web/files?name=notes.txt", nil)
	if err := auth.Sign(r, w.alice, nil, verifyAt); err != nil {
		t.Fatal(err)
	}
	noHash := &hub.Origin{Method: "POST", URI: "/v1/workspaces/web/files?name=notes.txt",
		Key: r.Header.Get(auth.KeyHeader), Time: r.Header.Get(auth.TimeHeader), Nonce: r.Header.Get(auth.NonceHeader), Signature: r.Header.Get(auth.SignatureHeader)}
	req := hub.Request{Op: OpFilesSave, Args: map[string]any{"name": "notes.txt", "sha256": ""}, Origin: noHash}
	if err := w.v.Check(&req); !errors.Is(err, ErrNeedsDevice) {
		t.Fatalf("a file without the signed hash passed: %v", err)
	}

	file := []byte(`{"command":"ls"}`)
	digest := sha256.Sum256(file)
	r2, _ := http.NewRequest("POST", "http://hub/v1/workspaces/web/run", nil)
	_ = auth.Sign(r2, w.alice, file, verifyAt)
	hashOnly := &hub.Origin{Method: "POST", URI: "/v1/workspaces/web/run", BodySHA256: hex.EncodeToString(digest[:]),
		Key: r2.Header.Get(auth.KeyHeader), Time: r2.Header.Get(auth.TimeHeader), Nonce: r2.Header.Get(auth.NonceHeader), Signature: r2.Header.Get(auth.SignatureHeader)}
	exec := hub.Request{Op: OpExec, Args: map[string]any{"command": ""}, Origin: hashOnly}
	if err := w.v.Check(&exec); !errors.Is(err, ErrNeedsDevice) {
		t.Fatalf("a command whose body was left out passed: %v", err)
	}

	odd := hub.Request{Op: OpSessionsSend, Args: map[string]any{"name": "build", "text": "make", "submit": true},
		Origin: signed(t, w.alice, "POST", "/v1/workspaces/web/sessions/build/input", `{"text":"make","submit":"no"}`)}
	if err := w.v.Check(&odd); !errors.Is(err, ErrNeedsDevice) {
		t.Fatalf("a submit that is not true or false passed: %v", err)
	}
}

func TestAWorkspacesSentinelRefusesAnyOtherWorkspace(t *testing.T) {
	o := Ops{Workspace: "web", Only: "web"}
	for _, req := range []hub.Request{
		{ID: "1", Op: "run", Workspace: "api", Args: map[string]any{"command": "id"}},
		{ID: "2", Op: "stats"},
		{ID: "3", Op: "run", Workspace: "web", User: "root", Args: map[string]any{"command": "id"}},
	} {
		if resp := o.Handle(context.Background(), req); resp.OK || resp.Kind != KindForbidden {
			t.Fatalf("%+v ran: %+v", req, resp)
		}
	}
}

func TestAChangeRunBeforeARestartIsNotRunAgain(t *testing.T) {
	w := newVerifyWorld(t)
	w.v.SeenFile = filepath.Join(t.TempDir(), "seen-changes")
	origin := signed(t, w.alice, "POST", "/v1/workspaces/web/sessions/build/input", `{"text":"make"}`)
	req := func() *hub.Request {
		return &hub.Request{Op: OpSessionsSend, Args: map[string]any{"name": "build", "text": "make", "submit": true}, Origin: origin}
	}
	if err := w.v.Check(req()); err != nil {
		t.Fatal(err)
	}
	restarted := newVerifyWorld(t)
	restarted.v.Devices, restarted.v.SeenFile = w.v.Devices, w.v.SeenFile
	if err := restarted.v.Check(req()); !errors.Is(err, ErrNeedsDevice) || !strings.Contains(err.Error(), "already sent once") {
		t.Fatalf("a change relayed again after a restart ran: %v", err)
	}
	loadSeen(w.v.SeenFile, verifyAt.Add(time.Hour))
	body, _ := os.ReadFile(w.v.SeenFile)
	if strings.Contains(string(body), origin.Nonce) {
		t.Fatal("a change long out of time is still kept")
	}
}

func TestAChangeIsKeptForTwiceTheSkewAfterItArrived(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen-changes")
	s := loadSeen(path, verifyAt)
	if ok, err := s.fresh("k n", verifyAt); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, _ := loadSeen(path, verifyAt.Add(2*auth.MaxSkew)).fresh("k n", verifyAt.Add(2*auth.MaxSkew)); ok {
		t.Fatal("a change still in time ran again")
	}
	if ok, _ := loadSeen(path, verifyAt.Add(2*auth.MaxSkew+time.Second)).fresh("k n", verifyAt.Add(2*auth.MaxSkew+time.Second)); !ok {
		t.Fatal("a change out of time was still kept")
	}
}

func TestChangesAreRefusedWhileTheKeptOnesCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "seen-changes")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	w := newVerifyWorld(t)
	w.v.SeenFile = path
	req := &hub.Request{Op: OpSessionsSend, Args: map[string]any{"name": "build", "text": "make", "submit": true},
		Origin: signed(t, w.alice, "POST", "/v1/workspaces/web/sessions/build/input", `{"text":"make"}`)}
	if err := w.v.Check(req); !errors.Is(err, ErrNeedsDevice) {
		t.Fatalf("a change ran though the kept changes could not be read: %v", err)
	}
}

func TestPastTheCutOverOnlyTheDeviceThatAskedReadsASessionsScreen(t *testing.T) {
	w := newVerifyWorld(t)
	before := hub.Request{Op: OpSessionsScreen, Workspace: "web", User: "root", Args: map[string]any{"name": "build", "lines": 0}}
	if err := w.v.Check(&before); err != nil {
		t.Fatalf("the hub's own screen read with no cut-over: %v", err)
	}
	w.v.HubCommandsUntil = verifyAt.Add(-time.Hour)
	for _, op := range []string{OpSessionsScreen, OpSessionsStream} {
		req := hub.Request{Op: op, Workspace: "web", User: "root", Args: map[string]any{"name": "build", "lines": 0, "output": "o1"}}
		if err := w.v.Check(&req); !errors.Is(err, ErrNeedsDevice) || !strings.Contains(err.Error(), "screen is read only") {
			t.Fatalf("%s on the hub's word past the cut-over: %v", op, err)
		}
	}
	list := hub.Request{Op: OpSessionsList, Workspace: "web", User: "root"}
	if err := w.v.Check(&list); err != nil {
		t.Fatalf("listing sessions stays with the hub: %v", err)
	}

	screen := hub.Request{Op: OpSessionsScreen, Workspace: "web", User: "root", Args: map[string]any{"name": "build", "lines": 40},
		Origin: signed(t, w.alice, "GET", "/v1/workspaces/web/sessions/build/screen?lines=40", "")}
	if err := w.v.Check(&screen); err != nil || screen.User != "web" {
		t.Fatalf("the device's own screen read: %v, as %q", err, screen.User)
	}
	stream := hub.Request{Op: OpSessionsStream, Workspace: "web", User: "root", Args: map[string]any{"name": "build", "output": "o2"},
		Origin: signed(t, w.alice, "GET", "/v1/workspaces/web/sessions/build/stream", "")}
	if err := w.v.Check(&stream); err != nil {
		t.Fatalf("the device's own stream, with the hub's output id: %v", err)
	}
	other := hub.Request{Op: OpSessionsScreen, Workspace: "web", Args: map[string]any{"name": "secrets", "lines": 40},
		Origin: signed(t, w.alice, "GET", "/v1/workspaces/web/sessions/build/screen?lines=40", "")}
	if err := w.v.Check(&other); !errors.Is(err, ErrNeedsDevice) {
		t.Fatalf("a signed read of one session opened another: %v", err)
	}
	again := hub.Request{Op: OpSessionsScreen, Workspace: "web", Args: map[string]any{"name": "build", "lines": 40}, Origin: screen.Origin}
	if err := w.v.Check(&again); !errors.Is(err, ErrNeedsDevice) {
		t.Fatalf("the hub read the screen again with a used signature: %v", err)
	}
	stranger := hub.Request{Op: OpSessionsScreen, Workspace: "web", Args: map[string]any{"name": "build", "lines": 0},
		Origin: signed(t, w.stranger, "GET", "/v1/workspaces/web/sessions/build/screen", "")}
	if err := w.v.Check(&stranger); !errors.Is(err, ErrNeedsDevice) {
		t.Fatalf("a stranger read a screen: %v", err)
	}
}

func TestAScreenReadIsRememberedInMemoryAndNeverWrittenToTheKeptChanges(t *testing.T) {
	w := newVerifyWorld(t)
	w.v.HubCommandsUntil = verifyAt.Add(-time.Hour)
	w.v.SeenFile = filepath.Join(t.TempDir(), "seen-changes")
	origin := signed(t, w.alice, "GET", "/v1/workspaces/web/sessions/build/screen", "")
	read := hub.Request{Op: OpSessionsScreen, Workspace: "web", Args: map[string]any{"name": "build", "lines": 0}, Origin: origin}
	if err := w.v.Check(&read); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(w.v.SeenFile); len(body) != 0 {
		t.Fatalf("a read was written to the kept changes: %q", body)
	}
	again := hub.Request{Op: OpSessionsScreen, Workspace: "web", Args: map[string]any{"name": "build", "lines": 0}, Origin: origin}
	if err := w.v.Check(&again); !errors.Is(err, ErrNeedsDevice) {
		t.Fatalf("a used signature read the screen again: %v", err)
	}
}
