package sentinel

import (
	"encoding/json"
	"sync"
	"time"
)

// Capabilities a sentinel with a Watch adds: it sends the machine's figures
// in the devmachine-app shape as they change, ports included.
const (
	CapEventsStats = "events.stats"
	CapEventsPorts = "events.ports"
)

// MinBetween is the least time between two beats a change sends to one hub.
const MinBetween = time.Second

// Watch holds the latest reading of the machine and wakes every hub
// connection when it changes.
type Watch struct {
	mu     sync.Mutex
	latest json.RawMessage
	subs   map[chan struct{}]struct{}
}

// Set records a reading that differs from the last one in what a client
// shows, and wakes every connection.
func (w *Watch) Set(v json.RawMessage) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.latest = v
	for ch := range w.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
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
