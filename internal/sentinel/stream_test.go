package sentinel

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/sessions"
)

func ownTmux(t *testing.T) func(args ...string) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "dm-tmux-")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("TMUX", "")
	t.Cleanup(func() {
		_ = exec.Command("tmux", "kill-server").Run()
		_ = os.RemoveAll(dir)
	})
	return func(args ...string) {
		t.Helper()
		if out, err := exec.Command("tmux", args...).CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
	}
}

func TestASessionStreamsThroughTheSentinelUntilTheHubsReaderLeaves(t *testing.T) {
	tmux := ownTmux(t)
	tmux("new-session", "-d", "-s", "work", "-x", "80", "-y", "10", "sh")
	signer, f := sentinelKey(t)
	hubKey, _ := sentinelKey(t)
	reg := hub.NewRegistry(hub.NewBroker())
	reg.SetSigner(hubKey)
	address, stopHub := startHub(t, "", f, reg)
	t.Cleanup(stopHub)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		_ = Run(ctx, Options{
			Hub: "http://" + address, Signer: signer, HubKey: hubKey.PublicKey(), Machine: "server",
			Handle: Ops{Local: remote.Local(), Current: "me"}.Handle,
		})
	}()
	waitFor(t, "the sentinel to list streaming", func() bool { _, has := reg.Capable("server", CapSessionsStream); return has })
	id, batches, done, err := reg.ExpectOutput("server", "")
	if err != nil {
		t.Fatal(err)
	}
	answered := make(chan hub.Response, 1)
	go func() {
		resp, _ := reg.Call(ctx, "server", hub.Request{Op: OpSessionsStream, User: "me", Args: map[string]any{"name": "work", "output": id}})
		answered <- resp
	}()
	var seen []sessions.Frame
	next := func(what string, ok func(sessions.Frame) bool) {
		t.Helper()
		for {
			select {
			case batch := <-batches:
				for _, raw := range batch {
					var fr sessions.Frame
					if err := json.Unmarshal(raw, &fr); err != nil {
						t.Fatal(err)
					}
					seen = append(seen, fr)
					if ok(fr) {
						return
					}
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("waited for %s; got %+v", what, seen)
			}
		}
	}
	next("the screen", func(fr sessions.Frame) bool { return fr.Kind == sessions.FrameScreen && fr.Width == 80 })
	start := time.Now()
	tmux("send-keys", "-t", "=work:", "echo out-$((3*3))", "Enter")
	next("the output", func(fr sessions.Frame) bool { return strings.Contains(string(fr.Data), "out-9") })
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("the output took %s", took)
	}
	done()
	tmux("send-keys", "-t", "=work:", "echo after", "Enter")
	select {
	case resp := <-answered:
		if resp.OK || !strings.Contains(resp.Error, hub.ErrOutputGone.Error()) {
			t.Fatalf("the stream ended with %+v", resp)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the sentinel kept streaming after the reader left")
	}
}

func TestAStreamPostsWhatCameWhileTheLastPostWasOnItsWay(t *testing.T) {
	tmux := ownTmux(t)
	tmux("new-session", "-d", "-s", "work", "sh")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	posts := make(chan []sessions.Frame, 100)
	release := make(chan struct{})
	first := true
	go func() {
		_ = stream(remote.OwnProcessGroup(ctx), remote.Local(), "work", func(_ context.Context, fs []sessions.Frame) error {
			if len(fs) == 0 {
				return nil
			}
			posts <- fs
			if first {
				first = false
				<-release
			}
			return nil
		})
	}()
	<-posts
	for i := range 5 {
		tmux("send-keys", "-t", "=work:", "echo line-"+string(rune('a'+i)), "Enter")
	}
	// Release the post only once the last line is on the screen, and so on
	// its way to the queue.
	waitFor(t, "the last line", func() bool {
		out, _ := exec.Command("tmux", "capture-pane", "-p", "-t", "=work:").Output()
		return strings.Contains(string(out), "\nline-e")
	})
	time.Sleep(300 * time.Millisecond)
	close(release)
	select {
	case batch := <-posts:
		text := ""
		for _, f := range batch {
			text += string(f.Data)
		}
		if !strings.Contains(text, "line-a") || !strings.Contains(text, "line-e") {
			t.Fatalf("the next post held %q", text)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("nothing posted after the first")
	}
}

func TestAStreamWhoseHubFallsBehindEndsRatherThanLag(t *testing.T) {
	tmux := ownTmux(t)
	tmux("new-session", "-d", "-s", "work", "sh")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stuck := make(chan struct{})
	defer close(stuck)
	ended := make(chan error, 1)
	go func() {
		ended <- stream(remote.OwnProcessGroup(ctx), remote.Local(), "work", func(ctx context.Context, fs []sessions.Frame) error {
			select {
			case <-stuck:
			case <-ctx.Done():
			}
			return ctx.Err()
		})
	}()
	time.Sleep(300 * time.Millisecond)
	tmux("send-keys", "-t", "=work:", "head -c 6000000 /dev/zero | tr '\\0' x", "Enter")
	select {
	case err := <-ended:
		if !errors.Is(err, errBehind) {
			t.Fatalf("ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the stream kept queueing")
	}
}
