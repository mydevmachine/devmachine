package hub

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// PingEvery is how often an idle stream carries a comment line, so a proxy in
// between never takes it for dead.
var PingEvery = BeatEvery

// Beat is what a sentinel posts every BeatEvery.
type Beat struct {
	Version string          `json:"version"`
	Stats   json.RawMessage `json:"stats,omitempty"`
	// Verifies says the sentinel checks the asking device's signature, so
	// the hub sends it typed operations with their origin.
	Verifies bool `json:"verifies,omitempty"`
	// Capabilities are what the sentinel can do beyond what every sentinel
	// does. A beat without them comes from a release that predates the list.
	Capabilities []string `json:"capabilities,omitempty"`
	// Machine is the machine's latest reading in the devmachine-app shape,
	// from a sentinel that watches it. An earlier sentinel sends none.
	Machine json.RawMessage `json:"machine,omitempty"`
	// Git is the repositories that moved since the sentinel's last beat to
	// this hub.
	Git []GitChange `json:"git,omitempty"`
}

// GitChange says what moved in a repository a session works in: head,
// index or refs.
type GitChange struct {
	Path    string   `json:"path"`
	Owner   string   `json:"owner,omitempty"`
	Changed []string `json:"changed"`
}

// ServeStream holds a sentinel's stream open and writes each request to it,
// one `data:` line per request, until the sentinel leaves or a newer stream
// for the same machine replaces it.
func (r *Registry) ServeStream(w http.ResponseWriter, req *http.Request, machine string) {
	r.ServeSentinel(w, req, Sentinel{Name: machine, Machine: machine})
}

// ServeSentinel is ServeStream for a sentinel known by its key.
func (r *Registry) ServeSentinel(w http.ResponseWriter, req *http.Request, id Sentinel) {
	rc := http.NewResponseController(w)
	// The link is there before the sentinel learns it is connected, or its
	// first beat, which lists what it can do, finds none and is dropped.
	l := r.AttachSentinel(id)
	defer r.Detach(l)
	startStream(w, rc)
	if err := rc.Flush(); err != nil {
		return
	}
	ping := time.NewTicker(PingEvery)
	defer ping.Stop()
	for {
		select {
		case <-req.Context().Done():
			return
		case <-l.Done():
			return
		case <-ping.C:
			if !writeFlush(w, rc, ": ping\n\n") {
				return
			}
		case call := <-l.Requests():
			sealed, err := r.Seal(call)
			if err != nil {
				r.refuse(l, call, err)
				continue
			}
			body, err := json.Marshal(sealed)
			if err != nil {
				r.refuse(l, call, err)
				continue
			}
			if !writeFlush(w, rc, "data: "+string(body)+"\n\n") {
				return
			}
		}
	}
}

// ServeEvents streams the broker's events to a client, after one `machine`
// event per known machine so the client starts from the current state.
func (r *Registry) ServeEvents(w http.ResponseWriter, req *http.Request) {
	rc := http.NewResponseController(w)
	events, cancel := r.broker.Subscribe()
	defer cancel()
	startStream(w, rc)
	q := req.URL.Query()
	wantStats, wantPorts, wantGit := q.Get(EventMachineStats) == "1", q.Get("ports") == "1", q.Get(EventGit) == "1"
	wantRecovery := q.Get(EventRecovery) == "1"
	for _, s := range r.Snapshot() {
		if !writeEvent(w, rc, Event{Type: "machine", Data: map[string]any{
			"name": s.Name, "online": s.Online, "last_seen": s.LastSeen,
		}}) {
			return
		}
		if wantStats && s.Online && len(s.Machine) > 0 {
			if !writeEvent(w, rc, Event{Type: EventMachineStats, Data: MachineStatsEvent{Name: s.Name, Stats: s.Machine}}) {
				return
			}
		}
	}
	if err := rc.Flush(); err != nil {
		return
	}
	// Session events only reach a client that asks for them, so a client
	// from before them keeps the stream it knows.
	var sessionEvents <-chan feedEvent
	if follow, scope := followSessions(req); follow {
		replay, sub, ok := r.feed.subscribe(lastEventID(req), scope)
		if !ok {
			writeFlush(w, rc, resetEvent)
			return
		}
		defer r.feed.unsubscribe(sub)
		for _, e := range replay {
			if !r.feed.writeEvent(w, rc, e) {
				return
			}
		}
		sessionEvents = sub.ch
	}
	ping := time.NewTicker(PingEvery)
	defer ping.Stop()
	for {
		select {
		case <-req.Context().Done():
			return
		case <-ping.C:
			if !writeFlush(w, rc, ": ping\n\n") {
				return
			}
		case e, ok := <-events:
			if !ok {
				return
			}
			// Readings and ports reach only a client that asks for them, so a
			// client from before them keeps the stream it knows.
			if (e.Type == EventMachineStats && !wantStats) || (e.Type == EventPort && !wantPorts) || (e.Type == EventGit && !wantGit) ||
				(e.Type == EventRecovery && !wantRecovery) {
				continue
			}
			if !writeEvent(w, rc, e) {
				return
			}
		case e, ok := <-sessionEvents:
			if !ok {
				writeFlush(w, rc, resetEvent)
				return
			}
			if !r.feed.writeEvent(w, rc, e) {
				return
			}
		}
	}
}

// ReadAnswer decodes a sentinel's answer and hands it to the waiting call.
func (r *Registry) ReadAnswer(body io.Reader, machine string) error {
	var resp Response
	if err := json.NewDecoder(body).Decode(&resp); err != nil {
		return fmt.Errorf("reading the answer: %w", err)
	}
	return r.Answer(machine, resp)
}

// ReadBeat decodes a sentinel's beat and records it.
func (r *Registry) ReadBeat(body io.Reader, sentinel string) error {
	var b Beat
	if err := json.NewDecoder(body).Decode(&b); err != nil {
		return fmt.Errorf("reading the beat: %w", err)
	}
	r.beat(sentinel, b, true)
	return nil
}

// startStream starts an event stream. The server's read deadline is lifted:
// it is meant for reading a request, and left in place it would end a stream
// that is still in use.
func startStream(w http.ResponseWriter, rc *http.ResponseController) {
	_ = rc.SetReadDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

func writeEvent(w io.Writer, rc *http.ResponseController, e Event) bool {
	body, err := json.Marshal(e.Data)
	if err != nil {
		return true
	}
	return writeFlush(w, rc, "event: "+e.Type+"\ndata: "+string(body)+"\n\n")
}

func writeFlush(w io.Writer, rc *http.ResponseController, s string) bool {
	if _, err := io.WriteString(w, s); err != nil {
		return false
	}
	return rc.Flush() == nil
}
