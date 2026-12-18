package sentinel

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/serve"
	"github.com/mydevmachine/devmachine/internal/sessions"
	"golang.org/x/crypto/ssh"
)

func sentinelKey(t *testing.T) (ssh.Signer, auth.File) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	var f auth.File
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))
	if err := f.Add(auth.Device{Name: "server", Role: auth.Sentinel, Key: line}); err != nil {
		t.Fatal(err)
	}
	return s, f
}

// startHub serves a hub on address ("" picks a port) and returns its address
// and a function that stops it.
func startHub(t *testing.T, address string, f auth.File, reg *hub.Registry) (string, func()) {
	t.Helper()
	if address == "" {
		address = "127.0.0.1:0"
	}
	var l net.Listener
	var err error
	for range 50 {
		if l, err = net.Listen("tcp", address); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = serve.Run(ctx, l, serve.Handler(nil, serve.Options{
			Clients: serve.OneToken(strings.Repeat("x", 32)),
			Devices: func() (auth.File, error) { return f, nil },
			Hub:     reg,
		}))
		close(done)
	}()
	return l.Addr().String(), func() { cancel(); <-done }
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTheSentinelAnswersTheHubAndComesBackAfterTheHubRestarts(t *testing.T) {
	saved := BackoffFirst
	BackoffFirst = 20 * time.Millisecond
	t.Cleanup(func() { BackoffFirst = saved })

	signer, f := sentinelKey(t)
	hubKey, _ := sentinelKey(t)
	reg := hub.NewRegistry(hub.NewBroker())
	reg.SetSigner(hubKey)
	address, stop := startHub(t, "", f, reg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = Run(ctx, Options{
			Hub: "http://" + address, Signer: signer, Version: "9.9.9",
			HubKey: hubKey.PublicKey(), Machine: "server",
			Handle: func(_ context.Context, r hub.Request) hub.Response {
				return hub.Response{OK: true, Result: json.RawMessage(`"` + r.Op + `"`)}
			},
			Stats: func(context.Context) (any, error) { return map[string]int{"load": 1}, nil },
		})
	}()
	waitFor(t, "the sentinel to connect", func() bool { return reg.Online("server") })
	resp, err := reg.Call(ctx, "server", hub.Request{Op: "stats"})
	if err != nil || string(resp.Result) != `"stats"` {
		t.Fatalf("Call() = %+v, %v", resp, err)
	}
	waitFor(t, "the first beat", func() bool {
		s, _ := reg.State("server")
		return s.Version == "9.9.9" && string(s.Stats) == `{"load":1}`
	})

	stop()
	waitFor(t, "the machine to go offline", func() bool { return !reg.Online("server") })
	_, stop = startHub(t, address, f, reg)
	defer stop()
	waitFor(t, "the sentinel to reconnect", func() bool { return reg.Online("server") })
}

func TestASentinelWithAnUntrustedKeyIsNeverOnline(t *testing.T) {
	_, f := sentinelKey(t)
	stranger, _ := sentinelKey(t)
	reg := hub.NewRegistry(hub.NewBroker())
	address, stop := startHub(t, "", f, reg)
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	err := session(ctx, Options{Hub: "http://" + address, Signer: stranger, HTTP: http.DefaultClient, Now: time.Now}, &auth.ReplayGuard{})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("session() = %v; want a 401", err)
	}
	if reg.Online("server") {
		t.Fatal("an untrusted key brought the machine online")
	}
}

func TestOpsAnswerLocksAndRefuseWhatTheyCannotDo(t *testing.T) {
	o := Ops{Lock: NewLock(t.TempDir())}
	ctx := context.Background()
	if r := o.Handle(ctx, hub.Request{ID: "1", Op: OpLockTake, Args: map[string]any{"holder": "alice-mac"}}); !r.OK {
		t.Fatalf("take: %+v", r)
	}
	r := o.Handle(ctx, hub.Request{ID: "2", Op: OpLockTake, Args: map[string]any{"holder": "bob-mac"}})
	if r.OK || r.Kind != KindLocked || !errors.Is(ErrorOf(r), ErrLocked) {
		t.Fatalf("a second holder: %+v", r)
	}
	if r := o.Handle(ctx, hub.Request{ID: "3", Op: OpLockRelease, Args: map[string]any{"holder": "alice-mac"}}); !r.OK {
		t.Fatalf("release: %+v", r)
	}
	if r := o.Handle(ctx, hub.Request{ID: "4", Op: OpLockShow}); !r.OK || !strings.Contains(string(r.Result), `"held":false`) {
		t.Fatalf("show after release: %+v", r)
	}
	if r := o.Handle(ctx, hub.Request{ID: "5", Op: "reboot"}); r.Kind != KindBadArgs {
		t.Fatalf("an op with no user: %+v", r)
	}
	if r := o.Handle(ctx, hub.Request{ID: "6", Op: "reboot", User: "alice"}); r.Kind != KindBadOp {
		t.Fatalf("an unknown op: %+v", r)
	}
}

func TestAStaleLockCanBeTaken(t *testing.T) {
	l := NewLock(t.TempDir())
	clock := time.Unix(1_800_000_000, 0)
	l.now = func() time.Time { return clock }
	if _, err := l.Take("alice-mac"); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(LockStale)
	if _, err := l.Take("bob-mac"); err != nil {
		t.Fatalf("a stale lock was kept: %v", err)
	}
}

func TestErrorKindsSurviveTheTrip(t *testing.T) {
	for _, err := range []error{sessions.ErrBadName, sessions.ErrNotFound, sessions.ErrExists, sessions.ErrBadKey} {
		back := ErrorOf(hub.Response{Kind: KindOf(err), Error: err.Error()})
		if !errors.Is(back, err) {
			t.Fatalf("%v came back as %v", err, back)
		}
	}
}

func TestAsUserRunsThroughSudoOnlyForAnotherAccount(t *testing.T) {
	base := &recorder{}
	if AsUser(base, "root", "root") != base {
		t.Fatal("the sentinel's own account went through sudo")
	}
	c := AsUser(base, "alice", "root")
	if _, err := c.Run(context.Background(), "tmux ls"); err != nil {
		t.Fatal(err)
	}
	want := `sudo -n -H -u 'alice' -- /bin/sh -c ` + quote(loginShell) + ` sh 'tmux ls'`
	if base.last != want {
		t.Fatalf("ran %q; want %q", base.last, want)
	}
}

func TestTheSentinelRunsOnlyWhatItsHubSignedForItsMachine(t *testing.T) {
	hubKey, _ := sentinelKey(t)
	forger, _ := sentinelKey(t)
	reg := hub.NewRegistry(hub.NewBroker())
	reg.SetSigner(hubKey)
	now := time.Unix(1_800_000_000, 0)
	o := Options{HubKey: hubKey.PublicKey(), Machine: "server", Now: func() time.Time { return now }}
	seal := func(r *hub.Registry, req hub.Request) []byte {
		t.Helper()
		env, err := r.Seal(req)
		if err != nil {
			t.Fatal(err)
		}
		line, _ := json.Marshal(env)
		return line
	}
	seen := &auth.ReplayGuard{}
	good := seal(reg, hub.Request{ID: "a1", Machine: "server", Time: now.Unix(), Op: OpRun})
	if _, err := o.open(good, seen); err != nil {
		t.Fatalf("the hub's own request: %v", err)
	}
	if _, err := o.open(good, seen); !errors.Is(err, auth.ErrReplayed) {
		t.Fatalf("the same request again: %v", err)
	}
	forged := hub.NewRegistry(hub.NewBroker())
	forged.SetSigner(forger)
	if _, err := o.open(seal(forged, hub.Request{ID: "a2", Machine: "server", Time: now.Unix(), Op: OpRun}), seen); err == nil {
		t.Fatal("a request another key signed was run")
	}
	if _, err := o.open(seal(reg, hub.Request{ID: "a3", Machine: "laptop", Time: now.Unix(), Op: OpRun}), seen); err == nil {
		t.Fatal("a request for another machine was run")
	}
	if _, err := o.open(seal(reg, hub.Request{ID: "a4", Machine: "server", Time: now.Add(-time.Hour).Unix(), Op: OpRun}), seen); !errors.Is(err, auth.ErrStale) {
		t.Fatalf("an old request: %v", err)
	}
	var env hub.Envelope
	_ = json.Unmarshal(seal(reg, hub.Request{ID: "a5", Machine: "server", Time: now.Unix(), Op: OpRun}), &env)
	env.Request = []byte(strings.Replace(string(env.Request), `"op":"run"`, `"op":"run","user":"root"`, 1))
	tampered, _ := json.Marshal(env)
	if _, err := o.open(tampered, seen); err == nil {
		t.Fatal("a changed request was run")
	}
	if err := Run(context.Background(), Options{Machine: "server"}); err == nil {
		t.Fatal("a sentinel started without the hub's key")
	}
}

func TestALongRequestLineIsReadWhole(t *testing.T) {
	long := strings.Repeat("x", 3<<20)
	rd := bufio.NewReaderSize(strings.NewReader("data: "+long+"\nnext\n"), 64*1024)
	line, err := readLine(rd)
	if err != nil || len(line) != len(long)+6 {
		t.Fatalf("len %d, %v", len(line), err)
	}
	if next, _ := readLine(rd); next != "next" {
		t.Fatalf("next = %q", next)
	}
	if _, err := readLine(bufio.NewReader(strings.NewReader(strings.Repeat("y", MaxLine+10)))); err == nil {
		t.Fatal("a line past MaxLine was read")
	}
}
