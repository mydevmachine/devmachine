package sentinel

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/mydevmachine/devmachine/internal/hub"
)

// Capabilities a sentinel with a Watch adds: it sends the machine's figures
// in the devmachine-app shape as they change, ports included.
const (
	CapEventsStats = "events.stats"
	CapEventsPorts = "events.ports"
	// CapEventsGit: it says when a repository a session works in moves.
	CapEventsGit = "events.git"
)

// gitKept is how many repository changes a Watch keeps for a connection
// that has not sent them yet; a connection further behind loses the oldest.
const gitKept = 256

// MinBetween is the least time between two beats a change sends to one hub.
const MinBetween = time.Second

// Watch holds the latest reading of the machine and wakes every hub
// connection when it changes.
type Watch struct {
	mu     sync.Mutex
	latest json.RawMessage
	subs   map[chan struct{}]struct{}
	// Git turns on repository changes, which AddGit queues.
	Git    bool
	git    []hub.GitChange
	gitSeq uint64
	// sent is, by hub, the last change that hub took: a connection that
	// comes back carries on from there instead of sending them again.
	sent map[string]uint64
}

func (w *Watch) sentTo(hubURL string) uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	if seq, ok := w.sent[hubURL]; ok {
		return seq
	}
	// A hub new to this sentinel starts from now: what moved before it
	// connected is not news to it.
	return w.gitSeq
}

func (w *Watch) markSent(hubURL string, seq uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.sent == nil {
		w.sent = map[string]uint64{}
	}
	w.sent[hubURL] = seq
}

// AddGit queues repository changes for every connection and wakes them.
func (w *Watch) AddGit(changes []hub.GitChange) {
	if len(changes) == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.git = append(w.git, changes...)
	w.gitSeq += uint64(len(changes))
	if over := len(w.git) - gitKept; over > 0 {
		w.git = w.git[over:]
	}
	w.wake()
}

// gitSince is the changes after the one numbered seq, and the number of the
// last.
func (w *Watch) gitSince(seq uint64) ([]hub.GitChange, uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	first := w.gitSeq - uint64(len(w.git))
	if seq < first {
		seq = first
	}
	return append([]hub.GitChange(nil), w.git[seq-first:]...), w.gitSeq
}

func (w *Watch) wake() {
	for ch := range w.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Set records a reading that differs from the last one in what a client
// shows, and wakes every connection.
func (w *Watch) Set(v json.RawMessage) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.latest = v
	w.wake()
}

// Latest is the last reading; nil before the first.
func (w *Watch) Latest() json.RawMessage {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.latest
}

func (w *Watch) subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	w.mu.Lock()
	if w.subs == nil {
		w.subs = map[chan struct{}]struct{}{}
	}
	w.subs[ch] = struct{}{}
	w.mu.Unlock()
	return ch, func() {
		w.mu.Lock()
		delete(w.subs, ch)
		w.mu.Unlock()
	}
}
