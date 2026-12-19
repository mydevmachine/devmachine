package hub

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mydevmachine/devmachine/internal/sessions"
)

// FeedBuffer is how many session events the hub keeps for a client that
// resumes: one that missed more reads the snapshot again.
const FeedBuffer = 512

// Session changes a feed publishes.
const (
	SessionCreated = "created"
	SessionEnded   = "ended"
	SessionChanged = "changed"
)

// SessionEvent is the data of a `session` event.
type SessionEvent struct {
	Workspace string `json:"workspace"`
	Machine   string `json:"machine"`
	// Revision counts the changes to this workspace's sessions: a client
	// that sees one skipped lost an event, and reads the snapshot again.
	Revision uint64           `json:"revision"`
	Change   string           `json:"change"`
	Session  sessions.Session `json:"session"`
}

// WorkspaceSessions is one workspace in the snapshot.
type WorkspaceSessions struct {
	Workspace string             `json:"workspace"`
	Machine   string             `json:"machine"`
	Revision  uint64             `json:"revision"`
	Sessions  []sessions.Session `json:"sessions"`
	Error     string             `json:"error,omitempty"`
}

// FeedSnapshot is every workspace's sessions as of one event id: a client opens
// the stream with that id as Last-Event-ID and misses nothing.
type FeedSnapshot struct {
	EventID    string              `json:"event_id"`
	Workspaces []WorkspaceSessions `json:"workspaces"`
}

type feedEvent struct {
	id        uint64
	workspace string
	event     Event
}

// Feed turns the sessions the hub reads into events: one per session that
// was created, ended or changed, numbered so a client can resume.
type Feed struct {
	mu sync.Mutex
	// epoch tells this hub's numbering from that of an earlier run, so a
	// client resuming from before a restart starts over.
	epoch      string
	seq        uint64
	workspaces map[string]*WorkspaceSessions
	buffer     []feedEvent
	// evicted is, per workspace, the id of the newest of its events the
	// buffer no longer holds: a client resuming before it starts over.
	evicted map[string]uint64
	subs    map[*feedSub]struct{}
}

type feedSub struct {
	ch    chan feedEvent
	scope []string
}

// NewFeed returns an empty feed.
func NewFeed() *Feed {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return &Feed{epoch: hex.EncodeToString(b), evicted: map[string]uint64{}, workspaces: map[string]*WorkspaceSessions{}, subs: map[*feedSub]struct{}{}}
}

// Watched says whether any client follows sessions now.
func (f *Feed) Watched() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs) > 0
}

// Update records what a workspace holds now and publishes what changed.
// Readings that only age a session (its age, its last activity) are not a
// change.
func (f *Feed) Update(workspace, machine string, now []sessions.Session, readErr error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.workspaces[workspace]
	if w == nil {
		w = &WorkspaceSessions{Workspace: workspace, Machine: machine}
		f.workspaces[workspace] = w
	}
	if readErr != nil {
		w.Error = readErr.Error()
		return
	}
	w.Error, w.Machine = "", machine
	before := map[string]sessions.Session{}
	for _, s := range w.Sessions {
		before[s.Name] = s
	}
	for _, s := range now {
		old, had := before[s.Name]
		delete(before, s.Name)
		switch {
		case !had:
			f.publish(w, SessionCreated, s)
		case !sameSession(old, s):
			f.publish(w, SessionChanged, s)
		}
	}
	ended := make([]string, 0, len(before))
	for name := range before {
		ended = append(ended, name)
	}
	slices.Sort(ended)
	for _, name := range ended {
		f.publish(w, SessionEnded, before[name])
	}
	w.Sessions = slices.Clone(now)
}

func sameSession(a, b sessions.Session) bool {
	return a.Windows == b.Windows && a.Path == b.Path && a.Branch == b.Branch && a.Busy == b.Busy &&
		a.Attention == b.Attention && a.CreatedAt.Equal(b.CreatedAt) && slices.Equal(a.Harnesses, b.Harnesses)
}

func (f *Feed) publish(w *WorkspaceSessions, change string, s sessions.Session) {
	f.seq++
	w.Revision++
	e := feedEvent{id: f.seq, workspace: w.Workspace, event: Event{Type: "session", Data: SessionEvent{
		Workspace: w.Workspace, Machine: w.Machine, Revision: w.Revision, Change: change, Session: s,
	}}}
	f.buffer = append(f.buffer, e)
	if over := len(f.buffer) - FeedBuffer; over > 0 {
		for _, old := range f.buffer[:over] {
			f.evicted[old.workspace] = old.id
		}
		f.buffer = slices.Delete(f.buffer, 0, over)
	}
	for sub := range f.subs {
		if !sub.wants(e.workspace) {
			continue
		}
		select {
		case sub.ch <- e:
		default:
			// A client too slow to keep up is told to start over, rather
			// than left with a gap it might not notice.
			close(sub.ch)
			delete(f.subs, sub)
		}
	}
}

func (s *feedSub) wants(workspace string) bool {
	return len(s.scope) == 0 || slices.Contains(s.scope, workspace)
}

// Retain forgets the workspaces not in names, each session of theirs
// published as ended: a workspace taken out of the configuration.
func (f *Feed) Retain(names []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for name, w := range f.workspaces {
		if slices.Contains(names, name) {
			continue
		}
		for _, s := range w.Sessions {
			f.publish(w, SessionEnded, s)
		}
		delete(f.workspaces, name)
	}
}

// Stale marks a workspace as not read just now, keeping its last sessions:
// its machine went offline.
func (f *Feed) Stale(workspace, reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if w := f.workspaces[workspace]; w != nil {
		w.Error = reason
	}
}

// Snapshot is the current state of the workspaces in scope, every one when
// scope is empty.
func (f *Feed) Snapshot(scope []string) FeedSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := FeedSnapshot{EventID: f.id(f.seq), Workspaces: []WorkspaceSessions{}}
	names := make([]string, 0, len(f.workspaces))
	for name := range f.workspaces {
		if len(scope) == 0 || slices.Contains(scope, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		w := *f.workspaces[name]
		w.Sessions = slices.Clone(w.Sessions)
		if w.Sessions == nil {
			w.Sessions = []sessions.Session{}
		}
		out.Workspaces = append(out.Workspaces, w)
	}
	return out
}

// subscribe returns the buffered events after since, then the live ones. ok
// is false when since is older than the buffer: the client reads the
// snapshot again.
func (f *Feed) subscribe(from string, scope []string) (replay []feedEvent, sub *feedSub, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	resume := from != ""
	var since uint64
	if resume {
		epoch, n, found := strings.Cut(from, ".")
		seq, err := strconv.ParseUint(n, 10, 64)
		if !found || err != nil || epoch != f.epoch || seq > f.seq {
			return nil, nil, false
		}
		for ws, id := range f.evicted {
			if id > seq && (len(scope) == 0 || slices.Contains(scope, ws)) {
				return nil, nil, false
			}
		}
		since = seq
	}
	if resume {
		for _, e := range f.buffer {
			if e.id > since && (len(scope) == 0 || slices.Contains(scope, e.workspace)) {
				replay = append(replay, e)
			}
		}
	}
	sub = &feedSub{ch: make(chan feedEvent, len(replay)+256), scope: scope}
	f.subs[sub] = struct{}{}
	return replay, sub, true
}

func (f *Feed) unsubscribe(sub *feedSub) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.subs[sub]; ok {
		delete(f.subs, sub)
		close(sub.ch)
	}
}

// followSessions says whether a client asked for session events, and for
// which workspaces: ?sessions=1, or one ?workspace= per workspace.
func followSessions(req *http.Request) (bool, []string) {
	q := req.URL.Query()
	scope := q["workspace"]
	return q.Get("sessions") == "1" || len(scope) > 0, scope
}

// lastEventID is where a client resumes from: the Last-Event-ID header a
// browser sends on reconnect, or ?since= for a client that cannot set it.
func lastEventID(req *http.Request) string {
	if raw := req.Header.Get("Last-Event-ID"); raw != "" {
		return raw
	}
	return req.URL.Query().Get("since")
}

func (f *Feed) id(seq uint64) string { return f.epoch + "." + strconv.FormatUint(seq, 10) }

func (f *Feed) writeEvent(w http.ResponseWriter, rc *http.ResponseController, e feedEvent) bool {
	body, err := json.Marshal(e.event.Data)
	if err != nil {
		return true
	}
	return writeFlush(w, rc, "id: "+f.id(e.id)+"\nevent: "+e.event.Type+"\ndata: "+string(body)+"\n\n")
}

// resetEvent tells a client its events can no longer be resumed: it reads
// the snapshot and opens the stream again from the snapshot's event id.
const resetEvent = "event: reset\ndata: {\"snapshot\":\"/v1/events/snapshot\"}\n\n"

// FeedEvery is how often a hub reads the sessions of the workspaces whose
// machine has a sentinel, while a client follows them.
const FeedEvery = 3 * time.Second
