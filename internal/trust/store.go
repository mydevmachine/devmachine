package trust

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
)

// LogFileName is the log in a hub's state directory, one entry a line.
const LogFileName = "trust.jsonl"

// ErrNoLog means the hub has an anchor but no entry yet: nobody is trusted
// until a device sends the genesis entry that hashes to it.
var ErrNoLog = errors.New("the trust registry has no entries yet")

// Store is a hub's copy of the log: verified when read, verified on every
// entry added, written whole on every change.
type Store struct {
	path   string
	anchor string

	mu      sync.Mutex
	log     []Entry
	state   State
	orphans []Entry
	pin     Head
	// recovered, when set, hears each recovery-key entry this store takes
	// that it did not hold before.
	recovered func(RecoveryUse)
}

// Pin makes the store take only a log that holds h: a branch that forked
// before it is refused, and a copy of its own that does not hold it gives
// way to one that does.
func (s *Store) Pin(h Head) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pin = h
}

// Open reads the log in dir, if any, and verifies it from anchor.
func Open(dir, anchor string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, LogFileName), anchor: anchor}
	sweepTemporary(s.path, time.Now())
	body, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", s.path, err)
	}
	var log []Entry
	scan := bufio.NewScanner(bytes.NewReader(body))
	scan.Buffer(make([]byte, 64*1024), 1024*1024)
	for scan.Scan() {
		if len(bytes.TrimSpace(scan.Bytes())) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(scan.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("reading %s: entry %d: %w", s.path, len(log), err)
		}
		log = append(log, e)
	}
	if err := scan.Err(); err != nil {
		return nil, fmt.Errorf("reading %s: %w", s.path, err)
	}
	if len(log) == 0 {
		return s, nil
	}
	state, err := Replay(anchor, log)
	if err != nil {
		return nil, fmt.Errorf("verifying %s: %w", s.path, err)
	}
	s.log, s.state = log, state
	return s, nil
}

// Anchor is the hash the log must start at.
func (s *Store) Anchor() string { return s.anchor }

// Log is a copy of the whole log.
func (s *Store) Log() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Entry(nil), s.log...)
}

// State is the replayed log; ErrNoLog before the genesis entry arrives,
// and ErrNotPinned while the log does not hold the pinned head.
func (s *Store) State() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.log) == 0 {
		return State{}, ErrNoLog
	}
	if !s.pin.holds(s.log) {
		return State{}, ErrNotPinned
	}
	return s.state, nil
}

// OnRecovery calls f with each entry signed by the recovery key that the
// store takes from now on, as an append or in an adopted log. It is called
// with the store locked: f must not call back into the store.
func (s *Store) OnRecovery(f func(RecoveryUse)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recovered = f
}

// tell calls recovered for the uses in after that before does not hold.
func (s *Store) tell(before, after []RecoveryUse) {
	if s.recovered == nil {
		return
	}
	seen := map[RecoveryUse]bool{}
	for _, u := range before {
		seen[u] = true
	}
	for _, u := range after {
		if !seen[u] {
			s.recovered(u)
		}
	}
}

// Orphans are the entries a merge dropped, for their writers to sign again.
func (s *Store) Orphans() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Entry(nil), s.orphans...)
}

// Append adds one entry: the genesis entry when the log is empty, the next
// valid entry otherwise. ErrConflict means it does not extend the head.
func (s *Store) Append(e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var next State
	var err error
	if !s.pin.holds(append(append([]Entry(nil), s.log...), e)) {
		return ErrNotPinned
	}
	if len(s.log) == 0 {
		next, err = Replay(s.anchor, []Entry{e})
	} else {
		next = s.state
		err = next.Apply(e)
	}
	if err != nil {
		return err
	}
	log := append(append([]Entry(nil), s.log...), e)
	if err := s.write(log); err != nil {
		return err
	}
	s.tell(s.state.RecoveryUses, next.RecoveryUses)
	s.log, s.state = log, next
	return nil
}

// Adopt merges a log another hub holds. It reports whether this log
// changed.
func (s *Store) Adopt(theirs []Entry) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(theirs) == 0 {
		return false, nil
	}
	if !s.pin.holds(theirs) {
		return false, ErrNotPinned
	}
	if len(s.log) == 0 || !s.pin.holds(s.log) {
		state, err := Replay(s.anchor, theirs)
		if err != nil {
			return false, err
		}
		if err := s.write(theirs); err != nil {
			return false, err
		}
		s.tell(s.state.RecoveryUses, state.RecoveryUses)
		s.log, s.state = append([]Entry(nil), theirs...), state
		return true, nil
	}
	// Merge may drop this hub's own entries for the other branch: that is the
	// fork rule every hub applies alike, and it never drops a removal or a
	// recovery rotation for a branch without one (two such branches are
	// refused, and nothing is adopted).
	merged, orphans, err := Merge(s.anchor, s.log, theirs)
	if err != nil {
		return false, err
	}
	if !s.pin.holds(merged) {
		return false, ErrNotPinned
	}
	same, err := Extends(merged, s.log)
	if err != nil {
		return false, err
	}
	if same && len(merged) == len(s.log) {
		return false, nil
	}
	state, err := Replay(s.anchor, merged)
	if err != nil {
		return false, err
	}
	if err := s.write(merged); err != nil {
		return false, err
	}
	s.tell(s.state.RecoveryUses, state.RecoveryUses)
	s.log, s.state = append([]Entry(nil), merged...), state
	s.orphans = keepOrphans(s.log, s.orphans, orphans)
	return true, nil
}

// maxOrphans bounds what a peer serving a competing branch over and over
// can make a hub keep.
const maxOrphans = 100

// keepOrphans adds the new orphans to the kept ones, once each, without
// those the log now holds, newest last, at most maxOrphans.
func keepOrphans(log, kept, more []Entry) []Entry {
	inLog := map[string]bool{}
	for _, e := range log {
		if h, err := e.Hash(); err == nil {
			inLog[h] = true
		}
	}
	seen := map[string]bool{}
	var out []Entry
	for _, e := range append(append([]Entry(nil), kept...), more...) {
		h, err := e.Hash()
		if err != nil || inLog[h] || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, e)
	}
	if len(out) > maxOrphans {
		out = out[len(out)-maxOrphans:]
	}
	return out
}

// AuthFile is the trusted devices in the form request checks already read.
// Before the genesis entry, and while the log does not hold the pinned head,
// it trusts nobody.
func (s *Store) AuthFile() (auth.File, error) {
	state, err := s.State()
	if errors.Is(err, ErrNoLog) || errors.Is(err, ErrNotPinned) {
		return auth.File{Format: 1}, nil
	}
	if err != nil {
		return auth.File{Format: 1}, err
	}
	return state.AuthFile(), nil
}

// AuthFile is the state's devices as an auth file, for request checks.
func (s State) AuthFile() auth.File {
	f := auth.File{Format: 1}
	for _, d := range s.Devices {
		f.Devices = append(f.Devices, auth.Device{Name: d.Name, Role: d.Role, Key: d.Key, Machine: d.Machine, Workspace: d.Workspace, Added: d.Added})
	}
	return f
}

func (s *Store) write(log []Entry) error {
	var buf bytes.Buffer
	for _, e := range log {
		line, err := json.Marshal(e)
		if err != nil {
			return err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	if err := writeSynced(s.path, buf.Bytes()); err != nil {
		return fmt.Errorf("writing %s: %w", s.path, err)
	}
	return nil
}

// writeSynced replaces path with body so that a crash leaves either the old
// log or the new one: a temporary file of its own in the same folder, synced,
// renamed over path, and the folder synced so the rename lasts. Two writers
// never share the temporary file.
func writeSynced(path string, body []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(body); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// sweepTemporary removes what writeSynced left of path when a crash stopped
// it before the rename. A file younger than a minute may be another
// process's write in progress, so it stays.
func sweepTemporary(path string, now time.Time) {
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".*"))
	for _, f := range left {
		if info, err := os.Stat(f); err == nil && now.Sub(info.ModTime()) > time.Minute {
			_ = os.Remove(f)
		}
	}
}
