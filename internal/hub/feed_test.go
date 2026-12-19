package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/sessions"
)

func session(name string, busy bool, age int64) sessions.Session {
	return sessions.Session{Name: name, Windows: 1, Path: "/home/web", Busy: busy, AgeSeconds: age,
		CreatedAt: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC), Harnesses: []string{"claude"}}
}

type sseEvent struct {
	id, kind string
	data     SessionEvent
}

// follow opens /events with the query and header given, and returns what
// it reads.
func follow(t *testing.T, ctx context.Context, url, query, lastID string) <-chan sseEvent {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, "GET", url+"/events"+query, nil)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan sseEvent, 64)
	go func() {
		defer resp.Body.Close()
		defer close(out)
		sc := bufio.NewScanner(resp.Body)
		var e sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "id: "):
				e.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "event: "):
				e.kind = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &e.data)
			case line == "" && e.kind != "":
				out <- e
				e = sseEvent{}
			}
		}
	}()
	return out
}

func next(t *testing.T, events <-chan sseEvent, kind string) sseEvent {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e, ok := <-events:
			if !ok {
				t.Fatalf("the stream ended before a %s event", kind)
			}
			if e.kind == kind {
				return e
			}
		case <-timeout:
			t.Fatalf("no %s event", kind)
		}
	}
}

func waitWatched(t *testing.T, f *Feed) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !f.Watched() {
		if time.Now().After(deadline) {
			t.Fatal("the client never subscribed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAFeedPublishesOnlyRealChangesWithRevisions(t *testing.T) {
	f := NewFeed()
	f.Update("web", "main", []sessions.Session{session("build", false, 10)}, nil)
	f.Update("web", "main", []sessions.Session{session("build", false, 20)}, nil)
	f.Update("web", "main", []sessions.Session{session("build", true, 30), session("tests", false, 1)}, nil)
	f.Update("web", "main", []sessions.Session{session("tests", false, 2)}, nil)
	var got []string
	for _, e := range f.buffer {
		d := e.event.Data.(SessionEvent)
		got = append(got, d.Change+" "+d.Session.Name)
		if d.Revision != e.id {
			t.Fatalf("revision %d for event %d of one workspace", d.Revision, e.id)
		}
	}
	if strings.Join(got, ", ") != "created build, changed build, created tests, ended build" {
		t.Fatalf("events: %v", got)
	}
	snap := f.Snapshot(nil)
	if snap.EventID != f.id(4) || len(snap.Workspaces) != 1 || snap.Workspaces[0].Revision != 4 || snap.Workspaces[0].Sessions[0].Name != "tests" {
		t.Fatalf("snapshot %+v", snap)
	}
	f.Update("web", "main", nil, context.DeadlineExceeded)
	if s := f.Snapshot([]string{"web"}); s.Workspaces[0].Error == "" || len(s.Workspaces[0].Sessions) != 1 {
		t.Fatalf("a failed read changed the sessions: %+v", s)
	}
}

func TestSessionEventsReachOnlyAClientThatAsksAndResumeFromTheirID(t *testing.T) {
	r := testRegistry(t)
	srv := streamServer(t, r, "main")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	plain := follow(t, ctx, srv.URL, "", "")
	web := follow(t, ctx, srv.URL, "?workspace=web", "")
	waitWatched(t, r.Feed())
	r.Feed().Update("api", "main", []sessions.Session{session("deploy", false, 1)}, nil)
	r.Feed().Update("web", "main", []sessions.Session{session("build", false, 1)}, nil)
	first := next(t, web, "session")
	if first.data.Workspace != "web" || first.data.Change != SessionCreated || first.id == "" {
		t.Fatalf("first %+v", first)
	}
	r.Feed().Update("web", "main", []sessions.Session{session("build", true, 2)}, nil)
	next(t, web, "session")

	resumed := follow(t, ctx, srv.URL, "?sessions=1", first.id)
	again := next(t, resumed, "session")
	if again.data.Change != SessionChanged || again.data.Session.Name != "build" {
		t.Fatalf("resume replayed %+v", again)
	}

	select {
	case e := <-plain:
		if e.kind == "session" {
			t.Fatalf("a client that asked for nothing got %+v", e)
		}
	case <-time.After(200 * time.Millisecond):
	}
}

func TestAClientThatCannotResumeIsToldToReadTheSnapshot(t *testing.T) {
	r := testRegistry(t)
	srv := streamServer(t, r, "main")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, id := range []string{"0badbeef.1", r.Feed().epoch + ".99", "nonsense"} {
		if e := next(t, follow(t, ctx, srv.URL, "?sessions=1", id), "reset"); e.kind != "reset" {
			t.Fatalf("%s: %+v", id, e)
		}
	}
	for i := 0; i < FeedBuffer+2; i++ {
		r.Feed().Update("web", "main", []sessions.Session{session("build", i%2 == 0, 1)}, nil)
	}
	next(t, follow(t, ctx, srv.URL, "?sessions=1", r.Feed().id(1)), "reset")
}

func TestASlowClientIsResetRatherThanLeftWithAGap(t *testing.T) {
	f := NewFeed()
	_, sub, ok := f.subscribe("", nil)
	if !ok {
		t.Fatal("subscribe")
	}
	for i := 0; i < cap(sub.ch)+1; i++ {
		f.Update("web", "main", []sessions.Session{session("build", i%2 == 0, 1)}, nil)
	}
	n := 0
	for range sub.ch {
		n++
	}
	if n != cap(sub.ch) || f.Watched() {
		t.Fatalf("read %d, still watched %v", n, f.Watched())
	}
}

func TestAWorkspaceTakenOutEndsItsSessionsAndAnOfflineOneIsMarked(t *testing.T) {
	f := NewFeed()
	f.Update("web", "main", []sessions.Session{session("build", false, 1)}, nil)
	f.Update("api", "lab", []sessions.Session{session("deploy", false, 1)}, nil)
	f.Stale("api", "the machine lab has no sentinel online")
	f.Retain([]string{"api"})
	snap := f.Snapshot(nil)
	if len(snap.Workspaces) != 1 || snap.Workspaces[0].Workspace != "api" || snap.Workspaces[0].Error == "" {
		t.Fatalf("snapshot %+v", snap)
	}
	last := f.buffer[len(f.buffer)-1].event.Data.(SessionEvent)
	if last.Workspace != "web" || last.Change != SessionEnded {
		t.Fatalf("last event %+v", last)
	}
}

func TestAScopedClientResumesWhenOnlyOtherWorkspacesFilledTheBuffer(t *testing.T) {
	f := NewFeed()
	f.Update("web", "main", []sessions.Session{session("build", false, 1)}, nil)
	from := f.id(f.seq)
	for i := 0; i < FeedBuffer+2; i++ {
		f.Update("api", "main", []sessions.Session{session("deploy", i%2 == 0, 1)}, nil)
	}
	f.Update("web", "main", []sessions.Session{session("build", true, 1)}, nil)
	replay, _, ok := f.subscribe(from, []string{"web"})
	if !ok || len(replay) != 1 {
		t.Fatalf("ok %v, replay %d", ok, len(replay))
	}
	if _, _, ok := f.subscribe(from, nil); ok {
		t.Fatal("a client following everything resumed past evicted events")
	}
}
