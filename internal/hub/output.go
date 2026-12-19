package hub

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
)

// ErrOutputGone means nobody reads the output any more: the sentinel stops
// sending it.
var ErrOutputGone = errors.New("nobody reads this output any more")

// output is what a sentinel sends back for a request that stays open, such
// as a session's stream: the request names an id, and the sentinel posts
// what it has under that id, a batch at a time, while the hub's caller
// reads it. It is the input side channel the other way round.
type output struct {
	sentinel string
	batches  chan []json.RawMessage
	gone     chan struct{}
}

// outputQueued is how many batches wait for a slow reader before the
// sentinel's next post waits too, which slows the sentinel down.
const outputQueued = 8

// ExpectOutput makes an id the workspace's sentinel posts output under, and
// returns the batches it posts. An empty batch says the sentinel is still
// there. done drops the id; the sentinel's next post learns nobody reads.
func (r *Registry) ExpectOutput(machine, workspace string) (id string, batches <-chan []json.RawMessage, done func(), err error) {
	id, err = newID()
	if err != nil {
		return "", nil, nil, err
	}
	o := &output{batches: make(chan []json.RawMessage, outputQueued), gone: make(chan struct{})}
	r.mu.Lock()
	o.sentinel = machine
	if l := r.choose(machine, workspace); l != nil {
		o.sentinel = l.sentinel.Name
	}
	r.outputs[id] = o
	r.mu.Unlock()
	var once sync.Once
	return id, o.batches, func() {
		once.Do(func() {
			r.mu.Lock()
			delete(r.outputs, id)
			r.mu.Unlock()
			close(o.gone)
		})
	}, nil
}

// DeliverOutput hands a batch the sentinel posted to whoever reads the id,
// and only from the sentinel it was made for. It waits while the reader is
// behind, until ctx ends.
func (r *Registry) DeliverOutput(ctx context.Context, sentinel, id string, batch []json.RawMessage) error {
	r.mu.Lock()
	o, ok := r.outputs[id]
	r.mu.Unlock()
	if !ok || o.sentinel != sentinel {
		return ErrOutputGone
	}
	select {
	case o.batches <- batch:
		return nil
	case <-o.gone:
		return ErrOutputGone
	case <-ctx.Done():
		return ctx.Err()
	}
}
