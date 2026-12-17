package sentinel

import (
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
	saved := BackoffMin
	BackoffMin = 20 * time.Millisecond
	t.Cleanup(func() { BackoffMin = saved })

	signer, f := sentinelKey(t)
	reg := hub.NewRegistry(hub.NewBroker())
	address, stop := startHub(t, "", f, reg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = Run(ctx, Options{
			Hub: "http://" + address, Signer: signer, Version: "9.9.9",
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
	err := session(ctx, Options{Hub: "http://" + address, Signer: stranger, HTTP: http.DefaultClient, Now: time.Now})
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
	want := `sudo -n -H -u 'alice' -- /bin/bash -c 'cd ~ && tmux ls'`
	if base.last != want {
		t.Fatalf("ran %q; want %q", base.last, want)
	}
}
