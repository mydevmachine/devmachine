package sentinel

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/remote"
)

func TestAChangeInTheReadingReachesASubscribedClientWithinASecond(t *testing.T) {
	signer, f := sentinelKey(t)
	hubKey, _ := sentinelKey(t)
	broker := hub.NewBroker()
	events, stop := broker.Subscribe()
	defer stop()
	reg := hub.NewRegistry(broker)
	reg.SetSigner(hubKey)
	address, stopHub := startHub(t, "", f, reg)
	t.Cleanup(stopHub)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	watch := &Watch{}
	watch.Set(json.RawMessage(`{"load":{"load1":0.1},"ports":[{"port":22,"owner":"root"}]}`))
	go func() {
		_ = Run(ctx, Options{
			Hub: "http://" + address, Signer: signer, HubKey: hubKey.PublicKey(), Machine: "server",
			Handle: Ops{Local: remote.Local(), Current: "me"}.Handle, Watch: watch,
		})
	}()
	waitFor(t, "the first reading", func() bool { s, _ := reg.State("server"); return len(s.Machine) > 0 })
	if _, has := reg.Capable("server", CapEventsPorts); !has {
		t.Fatal("the sentinel did not list the ports it sends")
	}
	time.Sleep(MinBetween)
	start := time.Now()
	watch.Set(json.RawMessage(`{"load":{"load1":0.1},"ports":[{"port":22,"owner":"root"},{"port":3000,"owner":"alice"}]}`))
	for {
		select {
		case e := <-events:
			if p, ok := e.Data.(hub.PortEvent); ok && p.Port == 3000 && p.Change == "opened" {
				if took := time.Since(start); took > 1500*time.Millisecond {
					t.Fatalf("the new port took %s", took)
				}
				return
			}
		case <-time.After(3 * time.Second):
			t.Fatal("the new port never arrived")
		}
	}
}

func TestManyChangesWakeAConnectionOnce(t *testing.T) {
	w := &Watch{}
	ch, stop := w.subscribe()
	defer stop()
	for range 5 {
		w.Set(json.RawMessage(`{}`))
	}
	n := 0
	for {
		select {
		case <-ch:
			n++
			continue
		default:
		}
		break
	}
	if n != 1 || !strings.Contains(string(w.Latest()), "{}") {
		t.Fatalf("five changes woke the connection %d times", n)
	}
}

func TestARepositoryThatMovedReachesTheHubWithinASecond(t *testing.T) {
	signer, f := sentinelKey(t)
	hubKey, _ := sentinelKey(t)
	broker := hub.NewBroker()
	events, stop := broker.Subscribe()
	defer stop()
	reg := hub.NewRegistry(broker)
	reg.SetSigner(hubKey)
	address, stopHub := startHub(t, "", f, reg)
	t.Cleanup(stopHub)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	watch := &Watch{Git: true}
	go func() {
		_ = Run(ctx, Options{
			Hub: "http://" + address, Signer: signer, HubKey: hubKey.PublicKey(), Machine: "server",
			Handle: Ops{Local: remote.Local(), Current: "me"}.Handle, Watch: watch,
		})
	}()
	waitFor(t, "the sentinel to list git", func() bool { _, has := reg.Capable("server", CapEventsGit); return has })
	time.Sleep(MinBetween)
	start := time.Now()
	watch.AddGit([]hub.GitChange{{Path: "/home/alice/dev/app", Owner: "alice", Changed: []string{"head", "refs"}}})
	for {
		select {
		case e := <-events:
			if g, ok := e.Data.(hub.GitEvent); ok {
				if g.Path != "/home/alice/dev/app" || g.Owner != "alice" || g.Name != "server" {
					t.Fatalf("got %+v", g)
				}
				if took := time.Since(start); took > 1500*time.Millisecond {
					t.Fatalf("the change took %s", took)
				}
				return
			}
		case <-time.After(3 * time.Second):
			t.Fatal("the change never arrived")
		}
	}
}

func TestAConnectionBehindGetsEveryChangeItHasNotSent(t *testing.T) {
	w := &Watch{Git: true}
	w.AddGit([]hub.GitChange{{Path: "/a"}})
	w.AddGit([]hub.GitChange{{Path: "/b"}, {Path: "/c"}})
	got, last := w.gitSince(1)
	if len(got) != 2 || got[0].Path != "/b" || last != 3 {
		t.Fatalf("got %+v, %d", got, last)
	}
	for range gitKept + 10 {
		w.AddGit([]hub.GitChange{{Path: "/x"}})
	}
	if got, _ := w.gitSince(0); len(got) != gitKept {
		t.Fatalf("kept %d", len(got))
	}
}

func TestAHubThatComesBackGetsOnlyWhatItMissed(t *testing.T) {
	w := &Watch{Git: true}
	w.AddGit([]hub.GitChange{{Path: "/before"}})
	from := w.sentTo("http://hub")
	w.AddGit([]hub.GitChange{{Path: "/a"}, {Path: "/b"}})
	got, last := w.gitSince(from)
	if len(got) != 2 || got[0].Path != "/a" {
		t.Fatalf("a new hub got %+v", got)
	}
	w.markSent("http://hub", last)
	w.AddGit([]hub.GitChange{{Path: "/c"}})
	if again, _ := w.gitSince(w.sentTo("http://hub")); len(again) != 1 || again[0].Path != "/c" {
		t.Fatalf("a hub that came back got %+v", again)
	}
}
