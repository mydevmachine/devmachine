package hub

import (
	"errors"
	"io"
	"sync"
)

// errWithdrawn ends a read of an input whose request already finished: its
// body belongs to that request, and is not read past it.
var errWithdrawn = errors.New("the request that held this input has finished")

// input is a body the hub holds for one machine's sentinel to read once,
// such as a file on its way into a workspace: too long for a stream line,
// so the sentinel fetches it beside the request that names it.
type input struct {
	sentinel string
	body     *guarded
}

// guarded is a body that stops being read once withdrawn. Withdrawing waits
// for a read under way, so no read of the body outlasts its request.
type guarded struct {
	mu   sync.Mutex
	r    io.Reader
	done bool
}

func (g *guarded) Read(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.done {
		return 0, errWithdrawn
	}
	return g.r.Read(p)
}

func (g *guarded) stop() {
	g.mu.Lock()
	g.done = true
	g.mu.Unlock()
}

// Offer holds body for the machine's sentinel and returns the id a request
// names it by. withdraw drops it, read or not, and ends any read still under
// way; call it before the request that owns body ends.
func (r *Registry) Offer(machine string, body io.Reader) (id string, withdraw func(), err error) {
	return r.OfferFor(machine, "", body)
}

// OfferFor is Offer for the sentinel a request for the workspace goes to:
// no other sentinel of the machine, another workspace's least of all, can
// take it.
func (r *Registry) OfferFor(machine, workspace string, body io.Reader) (id string, withdraw func(), err error) {
	id, err = newID()
	if err != nil {
		return "", nil, err
	}
	g := &guarded{r: body}
	r.mu.Lock()
	target := machine
	if l := r.choose(machine, workspace); l != nil {
		target = l.sentinel.Name
	}
	r.inputs[id] = input{sentinel: target, body: g}
	r.mu.Unlock()
	return id, func() {
		r.mu.Lock()
		delete(r.inputs, id)
		r.mu.Unlock()
		g.stop()
	}, nil
}

// TakeInput hands over what was offered under id, once, and only to the
// sentinel it was offered for.
func (r *Registry) TakeInput(sentinel, id string) (io.Reader, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	in, ok := r.inputs[id]
	if !ok || in.sentinel != sentinel {
		return nil, false
	}
	delete(r.inputs, id)
	return in.body, true
}
