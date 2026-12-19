// Package hub is the side of the hub that sentinels talk to: which machines
// have a sentinel connected, the requests waiting for one, and the events the
// hub's clients follow.
package hub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"golang.org/x/crypto/ssh"
)

// OfflineAfter is how long a sentinel may stay silent before its machine
// counts as offline. Sentinels beat every BeatEvery.
const (
	BeatEvery    = 20 * time.Second
	OfflineAfter = 3 * BeatEvery
)

var (
	// ErrOffline means no sentinel is connected for the machine.
	ErrOffline = errors.New("no sentinel is connected for this machine")
	// ErrNoCall means an answer names a request nobody is waiting for.
	ErrNoCall = errors.New("no request is waiting for this answer")
)

// Request is one thing the hub asks a sentinel to do.
type Request struct {
	ID string `json:"id"`
	// Machine and Time are set by the hub, and signed with the rest: a
	// sentinel refuses a request meant for another machine or too old.
	Machine   string         `json:"machine"`
	Time      int64          `json:"time"`
	Op        string         `json:"op"`
	Workspace string         `json:"workspace,omitempty"`
	User      string         `json:"user,omitempty"`
	Args      map[string]any `json:"args,omitempty"`
	// Origin is what the device that asked signed, passed on untouched so
	// the sentinel can check the device itself. An earlier sentinel ignores
	// it.
	Origin *Origin `json:"origin,omitempty"`
}

// Origin is a device's signed API request, as the hub received it.
type Origin struct {
	Method string `json:"method"`
	URI    string `json:"uri"`
	// Body is the request's body; empty for a file, whose hash is in
	// BodySHA256 and whose bytes come beside the request.
	Body       []byte `json:"body,omitempty"`
	BodySHA256 string `json:"body_sha256,omitempty"`
	Key        string `json:"key"`
	Time       string `json:"time"`
	Nonce      string `json:"nonce"`
	Signature  string `json:"signature"`
}

// Response is a sentinel's answer to one request.
type Response struct {
	ID     string          `json:"id"`
	OK     bool            `json:"ok"`
	Kind   string          `json:"kind,omitempty"`
	Error  string          `json:"error,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
}

// MachineState is what the hub knows about one machine's sentinel.
type MachineState struct {
	Name     string          `json:"name"`
	Online   bool            `json:"online"`
	LastSeen time.Time       `json:"last_seen,omitzero"`
	Version  string          `json:"version,omitempty"`
	Stats    json.RawMessage `json:"stats,omitempty"`
	Verifies bool            `json:"verifies,omitempty"`
	// Capabilities are the sentinel's, from its latest beat; Listed says it
	// sent a list at all, which an earlier release does not.
	Capabilities []string `json:"capabilities,omitempty"`
	Listed       bool     `json:"-"`
}

// Link is one sentinel's open stream.
type Link struct {
	machine string
	out     chan Request
	done    chan struct{}
	once    sync.Once
}

// Requests is what the stream sends to the sentinel.
func (l *Link) Requests() <-chan Request { return l.out }

// Done is closed when another stream for the same machine replaced this one.
func (l *Link) Done() <-chan struct{} { return l.done }

func (l *Link) close() { l.once.Do(func() { close(l.done) }) }

// Registry is every sentinel the hub knows.
type Registry struct {
	mu      sync.Mutex
	links   map[string]*Link
	states  map[string]*MachineState
	pending map[string]pendingCall
	inputs  map[string]input
	broker  *Broker
	feed    *Feed
	now     func() time.Time
	signer  ssh.Signer
}

// Envelope is one line of a sentinel's stream: the request exactly as the
// hub signed it, and the signature, so a sentinel runs only what its hub sent.
type Envelope struct {
	Request   json.RawMessage `json:"request"`
	Signature string          `json:"signature"`
}

// SetSigner gives the hub the key it signs every request with. Sentinels
// pin the matching public key and refuse anything it did not sign.
func (r *Registry) SetSigner(s ssh.Signer) {
	r.mu.Lock()
	r.signer = s
	r.mu.Unlock()
}

// Seal signs a request for its stream.
func (r *Registry) Seal(req Request) (Envelope, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return Envelope{}, fmt.Errorf("encoding the request: %w", err)
	}
	r.mu.Lock()
	s := r.signer
	r.mu.Unlock()
	if s == nil {
		return Envelope{}, errors.New("the hub has no key to sign requests with")
	}
	sig, err := auth.SignBytes(s, body)
	if err != nil {
		return Envelope{}, err
	}
	return Envelope{Request: body, Signature: sig}, nil
}

type pendingCall struct {
	machine string
	answer  chan Response
}

// NewRegistry returns an empty registry publishing to broker.
func NewRegistry(broker *Broker) *Registry {
	return &Registry{
		links:   map[string]*Link{},
		states:  map[string]*MachineState{},
		pending: map[string]pendingCall{},
		inputs:  map[string]input{},
		broker:  broker,
		feed:    NewFeed(),
		now:     time.Now,
	}
}

// Feed is the session events this hub publishes.
func (r *Registry) Feed() *Feed { return r.feed }

// Attach opens a link for a machine's sentinel, replacing any older one.
func (r *Registry) Attach(machine string) *Link {
	l := &Link{machine: machine, out: make(chan Request, 16), done: make(chan struct{})}
	r.mu.Lock()
	if old := r.links[machine]; old != nil {
		old.close()
	}
	r.links[machine] = l
	s := r.state(machine)
	s.LastSeen = r.now()
	// What the sentinel can do is known again from its first beat on this
	// connection: it may have been replaced by an earlier release.
	s.Verifies, s.Capabilities, s.Listed = false, nil, false
	changed := r.setOnline(s, true)
	r.mu.Unlock()
	if changed {
		r.publishMachine(machine)
	}
	return l
}

// Detach closes a link, unless a newer one already replaced it.
func (r *Registry) Detach(l *Link) {
	r.mu.Lock()
	changed := false
	if r.links[l.machine] == l {
		delete(r.links, l.machine)
		changed = r.setOnline(r.state(l.machine), false)
		r.failPending(l.machine)
	}
	l.close()
	r.mu.Unlock()
	if changed {
		r.publishMachine(l.machine)
	}
}

// Call sends a request to a machine's sentinel and waits for its answer.
func (r *Registry) Call(ctx context.Context, machine string, req Request) (Response, error) {
	id, err := newID()
	if err != nil {
		return Response{}, err
	}
	req.ID = id
	req.Machine = machine
	req.Time = r.now().Unix()
	answer := make(chan Response, 1)
	r.mu.Lock()
	l := r.links[machine]
	if l == nil || !r.states[machine].Online {
		r.mu.Unlock()
		return Response{}, ErrOffline
	}
	r.pending[id] = pendingCall{machine: machine, answer: answer}
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.pending, id)
		r.mu.Unlock()
	}()

	select {
	case l.out <- req:
	case <-l.done:
		return Response{}, ErrOffline
	case <-ctx.Done():
		return Response{}, fmt.Errorf("sending to the sentinel on %s: %w", machine, ctx.Err())
	}
	select {
	case resp, ok := <-answer:
		if !ok {
			return Response{}, ErrOffline
		}
		return resp, nil
	case <-ctx.Done():
		return Response{}, fmt.Errorf("waiting for the sentinel on %s: %w", machine, ctx.Err())
	}
}

// Answer hands a sentinel's answer to the call waiting for it. A sentinel can
// only answer its own machine's requests.
func (r *Registry) Answer(machine string, resp Response) error {
	r.mu.Lock()
	call, ok := r.pending[resp.ID]
	if ok && call.machine == machine {
		delete(r.pending, resp.ID)
	}
	r.mu.Unlock()
	if !ok || call.machine != machine {
		return ErrNoCall
	}
	call.answer <- resp
	return nil
}

// refuse answers a call the hub could not send, so its caller does not wait
// for an answer that will never come.
func (r *Registry) refuse(req Request, err error) {
	_ = r.Answer(req.Machine, Response{ID: req.ID, OK: false, Kind: "hub-error", Error: err.Error()})
}

// Beat records that a machine's sentinel is alive, with its latest figures.
func (r *Registry) Beat(machine, version string, stats json.RawMessage) {
	r.mu.Lock()
	s := r.state(machine)
	s.LastSeen = r.now()
	s.Version = version
	if len(stats) > 0 {
		s.Stats = stats
	}
	changed := r.links[machine] != nil && r.setOnline(s, true)
	r.mu.Unlock()
	if changed {
		r.publishMachine(machine)
	}
	if len(stats) > 0 {
		r.broker.Publish(Event{Type: "stats", Data: map[string]any{"name": machine, "stats": stats}})
	}
}

// Close ends every open stream and event subscription, so a hub that is
// shutting down is not held open by connections that never finish on their own.
func (r *Registry) Close() {
	r.mu.Lock()
	for _, l := range r.links {
		l.close()
	}
	r.mu.Unlock()
	r.broker.Close()
}

// Sweep marks offline every machine whose sentinel went silent.
func (r *Registry) Sweep() {
	r.mu.Lock()
	var gone []string
	for name, s := range r.states {
		if s.Online && r.now().Sub(s.LastSeen) > OfflineAfter {
			s.Online = false
			r.failPending(name)
			gone = append(gone, name)
		}
	}
	r.mu.Unlock()
	for _, name := range gone {
		r.publishMachine(name)
	}
}

// Online says whether a machine's sentinel can take a request now.
func (r *Registry) Online(machine string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.states[machine]
	return s != nil && s.Online && r.links[machine] != nil
}

// State is what the hub knows about one machine.
func (r *Registry) State(machine string) (MachineState, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.states[machine]
	if !ok {
		return MachineState{Name: machine}, false
	}
	return *s, true
}

// Snapshot is every machine the hub has heard from, by name.
func (r *Registry) Snapshot() []MachineState {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]MachineState, 0, len(r.states))
	for _, s := range r.states {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Registry) state(machine string) *MachineState {
	s := r.states[machine]
	if s == nil {
		s = &MachineState{Name: machine}
		r.states[machine] = s
	}
	return s
}

func (r *Registry) setOnline(s *MachineState, online bool) bool {
	if s.Online == online {
		return false
	}
	s.Online = online
	return true
}

// failPending wakes every call waiting on a machine that just went away.
func (r *Registry) failPending(machine string) {
	for id, call := range r.pending {
		if call.machine == machine {
			close(call.answer)
			delete(r.pending, id)
		}
	}
}

func (r *Registry) publishMachine(machine string) {
	s, _ := r.State(machine)
	r.broker.Publish(Event{Type: "machine", Data: map[string]any{
		"name": s.Name, "online": s.Online, "last_seen": s.LastSeen,
	}})
}

func newID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("making a request id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// Capable says whether a machine's sentinel listed its capabilities, and if
// so whether name is among them. A sentinel that listed none predates the
// list: the caller cannot know, and falls back to what it did before.
func (r *Registry) Capable(machine, name string) (listed, has bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.states[machine]
	if !ok || !s.Listed {
		return false, false
	}
	return true, slices.Contains(s.Capabilities, name)
}

type originKey struct{}

// WithOrigin carries what the asking device signed down to the sentinel
// call made on its behalf.
func WithOrigin(ctx context.Context, o Origin) context.Context {
	return context.WithValue(ctx, originKey{}, o)
}

// OriginFrom is the origin WithOrigin put in ctx.
func OriginFrom(ctx context.Context) (Origin, bool) {
	o, ok := ctx.Value(originKey{}).(Origin)
	return o, ok
}
