// Package pair admits a new device with a single-use ticket: a principal
// asks a hub for one, the new device sends its public key with it, both
// screens show the same short code, and the principal approves. The hub only
// keeps the ticket's hash and the waiting request; the trust itself is
// written by the approving principal, as `auth add` would.
package pair

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
)

// Limits on a ticket's life.
const (
	DefaultTTL = 15 * time.Minute
	MaxTTL     = 24 * time.Hour
	// requestTTL is how long an answered ticket's request waits for a
	// principal, when the ticket itself would expire sooner.
	requestTTL = 15 * time.Minute
)

// Request states.
const (
	Pending  = "pending"
	Approved = "approved"
	Denied   = "denied"
	Expired  = "expired"
)

// Errors a caller tells apart.
var (
	ErrNoTicket = errors.New("the ticket is unknown, used or expired")
	ErrNotFound = errors.New("no pairing request with that id")
	ErrAnswered = errors.New("the request was already answered")
	ErrBadKey   = errors.New("the key is not one public key line")
	ErrBadName  = errors.New("the name holds letters, numbers, dots, underscores and hyphens only")
	ErrTaken    = errors.New("already trusted")
)

var (
	validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	validHash = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Ticket is what a hub keeps of a ticket: its hash, never the ticket.
type Ticket struct {
	ID      string    `json:"id"`
	Hash    string    `json:"-"`
	Role    auth.Role `json:"role"`
	Name    string    `json:"name,omitempty"`
	By      string    `json:"by"`
	Expires time.Time `json:"expires"`
	used    bool
}

// Request is a new device waiting for a principal.
type Request struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Role        auth.Role `json:"role"`
	Key         string    `json:"key"`
	Fingerprint string    `json:"fingerprint"`
	Created     time.Time `json:"created"`
	Expires     time.Time `json:"expires"`
	State       string    `json:"state"`
	By          string    `json:"by,omitempty"`
	// Ticket is the hash of the ticket it came with, which the hub signs
	// back so the device knows the hub it reached holds that ticket, and
	// which the principal that made it finds its own record of it by.
	Ticket string `json:"ticket"`
}

// Store is one hub's tickets, requests and revoked keys. Tickets and
// requests live in memory: a restart drops them, and the principal makes a
// new ticket. Revoked keys are kept on disk, so a restart does not let a
// revoked device back in before its removal reaches the hub.
type Store struct {
	mu       sync.Mutex
	tickets  map[string]*Ticket
	requests map[string]*Request
	revoked  map[string]revocation
	seen     map[string]time.Time
	conns    map[string]map[*conn]struct{}
	path     string
	Now      func() time.Time
}

type conn struct{ cancel func() }

// revocation is when a key was revoked here, and when the trust it had then
// was signed: only a trust signed again, with another time, lets it back.
type revocation struct {
	At    time.Time `json:"at"`
	Added time.Time `json:"added,omitempty"`
}

// UnmarshalJSON also reads a bare time, as the first version kept it.
func (r *revocation) UnmarshalJSON(b []byte) error {
	var at time.Time
	if err := json.Unmarshal(b, &at); err == nil {
		*r = revocation{At: at}
		return nil
	}
	type plain revocation
	return json.Unmarshal(b, (*plain)(r))
}

// clockSkew is how far ahead of this hub's clock a trust's time may be.
const clockSkew = 5 * time.Minute

// Open reads the revoked keys from stateDir.
func Open(stateDir string) (*Store, error) {
	s := &Store{
		tickets: map[string]*Ticket{}, requests: map[string]*Request{},
		revoked: map[string]revocation{}, seen: map[string]time.Time{}, conns: map[string]map[*conn]struct{}{},
		path: filepath.Join(stateDir, "pair-revoked.json"), Now: time.Now,
	}
	body, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("reading the revoked keys: %w", err)
	default:
		if err := json.Unmarshal(body, &s.revoked); err != nil {
			return nil, fmt.Errorf("reading %s: %w", s.path, err)
		}
	}
	return s, nil
}

// NewTicket keeps hash as a ticket a principal made, replacing the same
// principal's ticket nobody used yet.
func (s *Store) NewTicket(by, hash string, role auth.Role, name string, ttl time.Duration) (Ticket, error) {
	if !validHash.MatchString(hash) {
		return Ticket{}, errors.New("the ticket's hash is 64 hexadecimal digits")
	}
	switch {
	case role == auth.Sentinel && name == "":
		return Ticket{}, errors.New("a machine's ticket names the machine")
	case role != auth.Principal && role != auth.Sentinel:
		return Ticket{}, fmt.Errorf("a ticket admits a %s or a %s, not %q", auth.Principal, auth.Sentinel, role)
	}
	if name != "" && !validName.MatchString(name) {
		return Ticket{}, ErrBadName
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if ttl > MaxTTL {
		return Ticket{}, fmt.Errorf("a ticket lives at most %s", MaxTTL)
	}
	id, err := newID()
	if err != nil {
		return Ticket{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	for k, t := range s.tickets {
		if t.By == by && t.Role == role && !t.used {
			delete(s.tickets, k)
		}
	}
	t := &Ticket{ID: id, Hash: hash, Role: role, Name: name, By: by, Expires: s.Now().Add(ttl).UTC()}
	s.tickets[id] = t
	return *t, nil
}

// Redeem spends a ticket on a device's key and makes the request a
// principal answers. The device gets the name the ticket says, else the one
// it asks for, else its own deviceName. taken, when given, refuses a name or
// key already trusted before the ticket is spent, so the device can retry.
func (s *Store) Redeem(ticket, name, deviceName, key string, taken func(name, fingerprint string) error) (Request, error) {
	pub, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(key))
	if err != nil || len(strings.TrimSpace(string(rest))) > 0 {
		return Request{}, ErrBadKey
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
	hash := Hash(ticket)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	var found *Ticket
	for _, t := range s.tickets {
		if subtle.ConstantTimeCompare([]byte(t.Hash), []byte(hash)) == 1 {
			found = t
		}
	}
	if found == nil || found.used {
		return Request{}, ErrNoTicket
	}
	if found.Name != "" {
		name = found.Name
	}
	if name == "" {
		name = deviceName
	}
	if !validName.MatchString(name) {
		return Request{}, ErrBadName
	}
	if taken != nil {
		if err := taken(name, ssh.FingerprintSHA256(pub)); err != nil {
			return Request{}, err
		}
	}
	id, err := newID()
	if err != nil {
		return Request{}, err
	}
	found.used = true
	now := s.Now().UTC()
	expires := found.Expires
	if expires.Before(now.Add(requestTTL)) {
		expires = now.Add(requestTTL)
	}
	r := &Request{
		ID: id, Name: name, Role: found.Role, Key: line, Fingerprint: ssh.FingerprintSHA256(pub),
		Created: now, Expires: expires, State: Pending, Ticket: hash,
	}
	s.requests[id] = r
	return *r, nil
}

// Get is one request, expired ones included until they are dropped.
func (s *Store) Get(id string) (Request, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	r, ok := s.requests[id]
	if !ok {
		return Request{}, false
	}
	return *r, true
}

// Pending is the requests that wait for a principal, oldest first.
func (s *Store) Pending() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	out := []Request{}
	for _, r := range s.requests {
		if r.State == Pending {
			out = append(out, *r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// Decide records a principal's answer. Approving does not trust anybody: the
// principal wrote the trust before saying so here.
func (s *Store) Decide(id, by string, approve bool) (Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune()
	r, ok := s.requests[id]
	if !ok {
		return Request{}, ErrNotFound
	}
	if r.State != Pending {
		return *r, ErrAnswered
	}
	if approve {
		for _, other := range s.requests {
			if other != r && other.State == Approved && other.Name == r.Name {
				return *r, fmt.Errorf("another request for %s was approved: %w", r.Name, ErrTaken)
			}
		}
	}
	r.State, r.By = Denied, by
	if approve {
		r.State = Approved
	}
	return *r, nil
}

// prune expires requests and drops what is long over. Callers hold mu.
func (s *Store) prune() {
	now := s.Now()
	for k, t := range s.tickets {
		if now.After(t.Expires) {
			delete(s.tickets, k)
		}
	}
	for k, r := range s.requests {
		if r.State == Pending && now.After(r.Expires) {
			r.State = Expired
		}
		if now.After(r.Expires.Add(time.Hour)) {
			delete(s.requests, k)
		}
	}
}

// Revoke refuses the key from now on and ends what it has open. added is
// when the key's trust was signed, as this hub knows it, or zero.
func (s *Store) Revoke(fingerprint string, added time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revoked[fingerprint] = revocation{At: s.Now().UTC(), Added: added.UTC()}
	for c := range s.conns[fingerprint] {
		c.cancel()
	}
	return s.saveRevoked()
}

// Revoked says the key was revoked on this hub.
func (s *Store) Revoked(fingerprint string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.revoked[fingerprint]
	return ok
}

// Track notes a request the key has open, to end it if the key is revoked,
// and when the key was last used. The returned func forgets it. It reports
// false for a key revoked after it was trusted (added), under the same lock
// as Revoke, so no request slips between the two. A key trusted again after
// its revocation, on any hub's say, is let back in. When the hub knew the
// trust's time at the revocation, only another time counts as trusted again,
// so no writer's clock decides it.
func (s *Store) Track(fingerprint string, added time.Time, cancel func()) (func(), bool) {
	c := &conn{cancel: cancel}
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec, revoked := s.revoked[fingerprint]; revoked && !trustedAgain(rec, added, s.Now()) {
		return nil, false
	}
	s.seen[fingerprint] = s.Now().UTC()
	if s.conns[fingerprint] == nil {
		s.conns[fingerprint] = map[*conn]struct{}{}
	}
	s.conns[fingerprint][c] = struct{}{}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.conns[fingerprint], c)
		if len(s.conns[fingerprint]) == 0 {
			delete(s.conns, fingerprint)
		}
	}, true
}

func trustedAgain(rec revocation, added, now time.Time) bool {
	switch {
	case added.IsZero():
		return false
	case !rec.Added.IsZero():
		return !added.Equal(rec.Added)
	default:
		return added.After(rec.At) && !added.After(now.Add(clockSkew))
	}
}

// LastSeen is when each key last made a request to this hub since it
// started.
func (s *Store) LastSeen() map[string]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]time.Time, len(s.seen))
	for k, v := range s.seen {
		out[k] = v
	}
	return out
}

func (s *Store) saveRevoked() error {
	body, err := json.MarshalIndent(s.revoked, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(body, '\n'), 0o600); err != nil {
		return fmt.Errorf("saving the revoked keys: %w", err)
	}
	return os.Rename(tmp, s.path)
}

// NewTicketValue is a fresh ticket, or a link's code secret: 32 random
// bytes, URL-safe.
func NewTicketValue() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Hash is what a hub keeps of a ticket.
func Hash(ticket string) string {
	sum := sha256.Sum256([]byte("devmachine-pair-ticket\n" + ticket))
	return hex.EncodeToString(sum[:])
}

// Code is the short code both screens show, read from the link's secret, the
// key, and the role and name it is trusted as. The secret never reaches the
// hub, so neither the hub nor anyone on the way can make a key, or a name, of
// their own that shows the same code.
func Code(secret, keyLine string, role auth.Role, name string) string {
	keyLine = strings.TrimSpace(keyLine)
	if key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(keyLine)); err == nil {
		keyLine = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	}
	sum := sha256.Sum256([]byte("devmachine-pair-code-v2\n" + secret + "\n" + keyLine + "\n" + string(role) + "\n" + name))
	return fmt.Sprintf("%03d %03d", binary.BigEndian.Uint32(sum[:4])%1000, binary.BigEndian.Uint32(sum[4:8])%1000)
}

// answerContext is put in front of what a hub signs for a new device.
const answerContext = "devmachine-pair-v1\n"

// AnswerBytes is what a hub signs when it takes a ticket: the request, the
// key it came with and the ticket's hash, so the device knows the hub it
// reached is the one the link named, and holds that ticket.
func AnswerBytes(id, fingerprint, ticketHash string, role auth.Role, name string) []byte {
	return []byte(answerContext + id + "\n" + fingerprint + "\n" + ticketHash + "\n" + string(role) + "\n" + name)
}

// StateBytes is what a hub signs when it says where a request stands, so a
// device acts on an approval only when the hub the link names gave it.
func StateBytes(id, state string) []byte {
	return []byte("devmachine-pair-state-v1\n" + id + "\n" + state)
}

// Link is what the new device scans or pastes.
type Link struct {
	Hub    string
	HubKey string
	Ticket string
	// Secret goes only from the principal to the new device, never to the
	// hub: both screens' code is made from it.
	Secret string
	// Machine says the link enrolls a machine, whose sentinel joins, rather
	// than a device a person uses.
	Machine bool
}

const linkScheme = "devmachine"

// String is the link: devmachine://pair?hub=…&key=…&t=…&c=…
func (l Link) String() string {
	q := url.Values{"hub": {l.Hub}, "key": {l.HubKey}, "t": {l.Ticket}, "c": {l.Secret}}
	if l.Machine {
		q.Set("as", "machine")
	}
	return linkScheme + "://pair?" + q.Encode()
}

// ParseLink reads a link back.
func ParseLink(s string) (Link, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme != linkScheme || u.Host != "pair" {
		return Link{}, errors.New("not a pairing link: it starts with devmachine://pair?")
	}
	q := u.Query()
	l := Link{Hub: q.Get("hub"), HubKey: q.Get("key"), Ticket: q.Get("t"), Secret: q.Get("c"), Machine: q.Get("as") == "machine"}
	if as := q.Get("as"); as != "" && as != "machine" {
		return Link{}, fmt.Errorf("the link joins as %q, which this version does not know: update devmachine", as)
	}
	hub, err := url.Parse(l.Hub)
	if err != nil || (hub.Scheme != "http" && hub.Scheme != "https") || hub.Host == "" {
		return Link{}, errors.New("the link names no hub address")
	}
	if !strings.HasPrefix(l.HubKey, "SHA256:") || l.Ticket == "" {
		return Link{}, errors.New("the link is missing the hub's key or the ticket")
	}
	if l.Secret == "" {
		return Link{}, errors.New("the link has no code secret: make a new one with an up-to-date devmachine")
	}
	return l, nil
}

func newID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
