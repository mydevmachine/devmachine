// Package hub is the side of the hub that sentinels talk to: which machines
// have a sentinel connected, the requests waiting for one, and the events the
// hub's clients follow.
package hub

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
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
	// Machine is the latest reading in the devmachine-app shape, from a
	// sentinel that watches the machine.
	Machine json.RawMessage `json:"-"`
	// ports is what listened at the latest reading, by port, with its owner.
	ports map[int]string
}

// Sentinel is who a sentinel is, from the key it signs with: its name, the
// machine it answers for and, for a sentinel that runs as one workspace's
// account, that workspace. Never from what the sentinel sends.
type Sentinel struct {
	Name      string
	Machine   string
	Workspace string
}

// Link is one sentinel's open stream.
type Link struct {
	sentinel Sentinel
	out      chan Request
	done     chan struct{}
	once     sync.Once
	// What its latest beat said; known again from the first beat of each
	// connection.
	verifies     bool
	capabilities []string
	listed       bool
	// lastSeen is its latest beat, or when it attached; stale once it went
	// silent past OfflineAfter, until it beats again.
	lastSeen time.Time
	stale    bool
}

func (l *Link) live() bool { return !l.stale }

// Requests is what the stream sends to the sentinel.
func (l *Link) Requests() <-chan Request { return l.out }

// Done is closed when another stream for the same machine replaced this one.
func (l *Link) Done() <-chan struct{} { return l.done }

func (l *Link) close() { l.once.Do(func() { close(l.done) }) }

// Registry is every sentinel the hub knows.
type Registry struct {
	// readings keeps a machine's readings and their events in the order the
	// beats came: taken before mu, and held while they are published.
	readings sync.Mutex
	mu       sync.Mutex
	links    map[string]*Link
	states   map[string]*MachineState
	pending  map[string]pendingCall
	inputs   map[string]input
	outputs  map[string]*output
	broker   *Broker
	feed     *Feed
	now      func() time.Time
	signer   ssh.Signer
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
	machine  string
	sentinel string
	answer   chan Response
}

// NewRegistry returns an empty registry publishing to broker.
func NewRegistry(broker *Broker) *Registry {
	return &Registry{
		links:   map[string]*Link{},
		states:  map[string]*MachineState{},
		pending: map[string]pendingCall{},
		inputs:  map[string]input{},
		outputs: map[string]*output{},
		broker:  broker,
		feed:    NewFeed(),
		now:     time.Now,
	}
}

// Feed is the session events this hub publishes.
func (r *Registry) Feed() *Feed { return r.feed }

// Attach opens a link for the sentinel that answers for a whole machine
// under the machine's own name, as every sentinel did before workspaces had
// their own.
func (r *Registry) Attach(machine string) *Link {
	return r.AttachSentinel(Sentinel{Name: machine, Machine: machine})
}

// AttachSentinel opens a link for a sentinel, replacing any older one of the
// same sentinel.
func (r *Registry) AttachSentinel(id Sentinel) *Link {
	if id.Machine == "" {
		id.Machine = id.Name
	}
	l := &Link{sentinel: id, out: make(chan Request, 16), done: make(chan struct{}), lastSeen: r.now()}
	r.mu.Lock()
	if old := r.links[id.Name]; old != nil {
		old.close()
		r.failPendingOn(id.Name)
	}
	r.links[id.Name] = l
	s := r.state(id.Machine)
	s.LastSeen = r.now()
	changed := r.setOnline(s, true)
	r.mu.Unlock()
	if changed {
		r.publishMachine(id.Machine)
	}
	return l
}

// Detach closes a link, unless a newer one already replaced it. Its machine
// goes offline once none of its sentinels is connected.
func (r *Registry) Detach(l *Link) {
	id := l.sentinel
	r.mu.Lock()
	changed := false
	if r.links[id.Name] == l {
		delete(r.links, id.Name)
		r.failPendingOn(id.Name)
		if len(r.linksOf(id.Machine)) == 0 {
			changed = r.setOnline(r.state(id.Machine), false)
		}
	}
	l.close()
	r.mu.Unlock()
	if changed {
		r.publishMachine(id.Machine)
	}
}

// linksOf is every connected sentinel of a machine that is not silent, by
// name.
func (r *Registry) linksOf(machine string) []*Link {
	var out []*Link
	for _, l := range r.links {
		if l.sentinel.Machine == machine && l.live() {
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].sentinel.Name < out[j].sentinel.Name })
	return out
}

// choose is the sentinel a request goes to: the workspace's own, else the
// machine's. A request for no workspace (stats, the lock) goes only to the
// machine's: a workspace's sentinel runs as its account, never for the
// machine. Nil when none can take it.
func (r *Registry) choose(machine, workspace string) *Link {
	var whole *Link
	for _, l := range r.linksOf(machine) {
		switch {
		case workspace != "" && l.sentinel.Workspace == workspace:
			return l
		case l.sentinel.Workspace == "" && whole == nil:
			whole = l
		}
	}
	return whole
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
	l := r.choose(machine, req.Workspace)
	if l == nil || !r.states[machine].Online {
		r.mu.Unlock()
		if l == nil && req.Workspace != "" && r.states[machine] != nil && r.states[machine].Online {
			return Response{}, fmt.Errorf("%w: none answers for the workspace %s", ErrOffline, req.Workspace)
		}
		return Response{}, ErrOffline
	}
	r.pending[id] = pendingCall{machine: machine, sentinel: l.sentinel.Name, answer: answer}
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
// only answer the requests sent to it.
func (r *Registry) Answer(sentinel string, resp Response) error {
	r.mu.Lock()
	call, ok := r.pending[resp.ID]
	if ok && call.sentinel == sentinel {
		delete(r.pending, resp.ID)
	}
	r.mu.Unlock()
	if !ok || call.sentinel != sentinel {
		return ErrNoCall
	}
	call.answer <- resp
	return nil
}

// refuse answers a call the hub could not send, so its caller does not wait
// for an answer that will never come.
func (r *Registry) refuse(l *Link, req Request, err error) {
	_ = r.Answer(l.sentinel.Name, Response{ID: req.ID, OK: false, Kind: "hub-error", Error: err.Error()})
}

// Beat records that a machine's sentinel is alive, with its latest figures.
func (r *Registry) Beat(sentinel, version string, stats json.RawMessage) {
	r.beat(sentinel, Beat{Version: version, Stats: stats}, false)
}

// beat records a beat on the sentinel's open link; a sentinel with none is
// ignored. The machine's figures come from the machine's own sentinel while
// one is connected, and from a workspace's when none is: a workspace's sees
// the machine as its account does. With lists, it also takes what the
// sentinel says it can do.
func (r *Registry) beat(sentinel string, b Beat, lists bool) {
	r.readings.Lock()
	defer r.readings.Unlock()
	r.mu.Lock()
	l := r.links[sentinel]
	if l == nil {
		r.mu.Unlock()
		return
	}
	machine := l.sentinel.Machine
	l.lastSeen, l.stale = r.now(), false
	if lists {
		l.verifies, l.capabilities, l.listed = b.Verifies, b.Capabilities, b.Capabilities != nil
	}
	s := r.state(machine)
	s.LastSeen = r.now()
	whole := r.reader(machine) == l
	// The machine's own sentinel sees every repository; without it, each
	// workspace's sentinel sees its own, and none sees another's.
	var moved []GitEvent
	if len(b.Git) > 0 && (l.sentinel.Workspace == "" || r.choose(machine, "") == nil) {
		moved = gitEvents(machine, l.sentinel.Workspace, b.Git)
	}
	var reading json.RawMessage
	var ports []PortEvent
	if whole {
		s.Version = b.Version
		if len(b.Stats) > 0 {
			s.Stats = b.Stats
		}
		if len(b.Machine) > 0 && !bytes.Equal(b.Machine, s.Machine) {
			reading, s.Machine = b.Machine, b.Machine
			ports = s.portChanges(machine, b.Machine)
		}
	}
	changed := r.setOnline(s, true)
	r.mu.Unlock()
	if changed {
		r.publishMachine(machine)
	}
	if whole && len(b.Stats) > 0 {
		r.broker.Publish(Event{Type: "stats", Data: map[string]any{"name": machine, "stats": b.Stats}})
	}
	if reading != nil {
		r.broker.Publish(Event{Type: EventMachineStats, Data: MachineStatsEvent{Name: machine, Stats: reading}})
	}
	for _, p := range ports {
		r.broker.Publish(Event{Type: EventPort, Data: p})
	}
	for _, g := range moved {
		r.broker.Publish(Event{Type: EventGit, Data: g})
	}
}

// maxGitPerBeat is the most repository changes one beat may carry.
const maxGitPerBeat = 64

// gitEvents turns what a sentinel says moved into events, keeping only the
// kinds there are and a sane path. A workspace's sentinel speaks for its
// workspace only: the account it names is dropped, the workspace stands.
func gitEvents(machine, workspace string, changes []GitChange) []GitEvent {
	var out []GitEvent
	for _, g := range changes {
		if len(out) == maxGitPerBeat {
			break
		}
		if !strings.HasPrefix(g.Path, "/") || len(g.Path) > 4096 {
			continue
		}
		var kinds []string
		for _, k := range g.Changed {
			if (k == "head" || k == "index" || k == "refs") && !slices.Contains(kinds, k) {
				kinds = append(kinds, k)
			}
		}
		if len(kinds) == 0 {
			continue
		}
		owner := g.Owner
		if workspace != "" {
			owner = ""
		}
		out = append(out, GitEvent{Name: machine, Workspace: workspace, Path: g.Path, Owner: owner, Changed: kinds})
	}
	return out
}

// GitEvent says a repository a session works in moved. Workspace is set when
// a workspace's own sentinel saw it; Owner is the account working in it.
type GitEvent struct {
	Name      string   `json:"name"`
	Workspace string   `json:"workspace,omitempty"`
	Path      string   `json:"path"`
	Owner     string   `json:"owner,omitempty"`
	Changed   []string `json:"changed"`
}

// Event types a client gets only when it asks for them.
const (
	EventMachineStats = "machine_stats"
	EventPort         = "port"
	EventGit          = "git"
)

// MachineStatsEvent is a machine's reading in the devmachine-app shape.
type MachineStatsEvent struct {
	Name  string          `json:"name"`
	Stats json.RawMessage `json:"stats"`
}

// PortEvent says a TCP port started or stopped listening on a machine.
type PortEvent struct {
	Name   string  `json:"name"`
	Port   int     `json:"port"`
	Owner  *string `json:"owner"`
	Change string  `json:"change"`
}

// portChanges compares the ports of a reading with the last one's. The
// first reading is where the machine starts: it opens nothing.
func (s *MachineState) portChanges(machine string, reading json.RawMessage) []PortEvent {
	var r struct {
		Ports []struct {
			Port  int     `json:"port"`
			Owner *string `json:"owner"`
		} `json:"ports"`
	}
	if json.Unmarshal(reading, &r) != nil {
		return nil
	}
	now := map[int]string{}
	owners := map[int]*string{}
	for _, p := range r.Ports {
		owner := ""
		if p.Owner != nil {
			owner = *p.Owner
		}
		now[p.Port], owners[p.Port] = owner, p.Owner
	}
	before := s.ports
	s.ports = now
	if before == nil {
		return nil
	}
	var out []PortEvent
	ownerOf := func(owner string) *string {
		if owner == "" {
			return nil
		}
		return &owner
	}
	for port, owner := range before {
		if was, ok := now[port]; !ok || was != owner {
			out = append(out, PortEvent{Name: machine, Port: port, Owner: ownerOf(owner), Change: "closed"})
		}
	}
	for port, owner := range now {
		if was, ok := before[port]; !ok || was != owner {
			out = append(out, PortEvent{Name: machine, Port: port, Owner: owners[port], Change: "opened"})
		}
	}
	// By port, a port's closing before its opening when its owner changed.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Change == "closed" && out[j].Change != "closed"
	})
	return out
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
	for name, l := range r.links {
		if l.live() && r.now().Sub(l.lastSeen) > OfflineAfter {
			l.stale = true
			r.failPendingOn(name)
		}
	}
	for name, s := range r.states {
		if s.Online && len(r.linksOf(name)) == 0 {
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

// Online says whether one of a machine's sentinels can take a request now.
func (r *Registry) Online(machine string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.states[machine]
	return s != nil && s.Online && len(r.linksOf(machine)) > 0
}

// Sentinels is the name of every sentinel of the machine that is connected
// and not silent.
func (r *Registry) Sentinels(machine string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, l := range r.linksOf(machine) {
		out = append(out, l.sentinel.Name)
	}
	return out
}

// Serves says whether a request for the workspace on the machine has a
// sentinel to go to.
func (r *Registry) Serves(machine, workspace string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.states[machine]
	return s != nil && s.Online && r.choose(machine, workspace) != nil
}

// Verifies says whether the sentinel a request for the workspace goes to
// checks the asking device.
func (r *Registry) Verifies(machine, workspace string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.choose(machine, workspace)
	return l != nil && l.verifies
}

// State is what the hub knows about one machine.
func (r *Registry) State(machine string) (MachineState, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.states[machine]
	if !ok {
		return MachineState{Name: machine}, false
	}
	out := *s
	if l := r.choose(machine, ""); l != nil {
		out.Verifies, out.Capabilities, out.Listed = l.verifies, l.capabilities, l.listed
	}
	return out, true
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
	if !online {
		// A machine back from offline starts again from its next reading,
		// never from one taken before it went away.
		s.Machine, s.ports = nil, nil
	}
	return true
}

// reader is the sentinel whose readings stand for the machine: its own
// sentinel, else the first of its workspaces' by name. One source, so two
// views of the machine never take turns.
func (r *Registry) reader(machine string) *Link {
	if l := r.choose(machine, ""); l != nil {
		return l
	}
	if links := r.linksOf(machine); len(links) > 0 {
		return links[0]
	}
	return nil
}

// failPendingOn wakes every call waiting on a sentinel that just went away.
func (r *Registry) failPendingOn(sentinel string) {
	for id, call := range r.pending {
		if call.sentinel == sentinel {
			close(call.answer)
			delete(r.pending, id)
		}
	}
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
	return r.CapableFor(machine, "", name)
}

// CapableFor is Capable for the sentinel a request for the workspace goes to.
func (r *Registry) CapableFor(machine, workspace, name string) (listed, has bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.choose(machine, workspace)
	if l == nil || !l.listed {
		return false, false
	}
	return true, slices.Contains(l.capabilities, name)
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
