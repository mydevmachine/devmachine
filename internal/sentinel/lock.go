package sentinel

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// LockStale is how long a held lock counts. A sync that died without
// releasing it must not keep the machine locked forever.
const LockStale = 2 * time.Hour

// ErrLocked means somebody else holds the machine's lock.
var ErrLocked = errors.New("the machine is locked by another device")

// Holder is who holds the lock and since when.
type Holder struct {
	Holder string    `json:"holder"`
	Since  time.Time `json:"since"`
}

// Lock keeps two devices from changing one machine at the same time. It is a
// file, so it outlives a restart of the sentinel.
type Lock struct {
	mu   sync.Mutex
	path string
	now  func() time.Time
}

// NewLock returns the lock kept in dir.
func NewLock(dir string) *Lock {
	return &Lock{path: filepath.Join(dir, "sync.lock"), now: time.Now}
}

// Take gives the lock to holder, unless another holder has it and it is not stale.
func (l *Lock) Take(holder string) (Holder, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if cur, ok := l.read(); ok && cur.Holder != holder && l.now().Sub(cur.Since) < LockStale {
		return cur, fmt.Errorf("%w: %s since %s", ErrLocked, cur.Holder, cur.Since.Format(time.RFC3339))
	}
	h := Holder{Holder: holder, Since: l.now().UTC()}
	body, err := json.Marshal(h)
	if err != nil {
		return Holder{}, fmt.Errorf("encoding the lock: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return Holder{}, fmt.Errorf("creating %s: %w", filepath.Dir(l.path), err)
	}
	if err := os.WriteFile(l.path, body, 0o600); err != nil {
		return Holder{}, fmt.Errorf("writing %s: %w", l.path, err)
	}
	return h, nil
}

// Release frees the lock when holder has it.
func (l *Lock) Release(holder string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, ok := l.read()
	if !ok {
		return nil
	}
	if cur.Holder != holder {
		return fmt.Errorf("%w: %s holds it", ErrLocked, cur.Holder)
	}
	if err := os.Remove(l.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing %s: %w", l.path, err)
	}
	return nil
}

// Show returns the current holder, if any and not stale.
func (l *Lock) Show() (Holder, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, ok := l.read()
	if !ok || l.now().Sub(cur.Since) >= LockStale {
		return Holder{}, false
	}
	return cur, true
}

func (l *Lock) read() (Holder, bool) {
	body, err := os.ReadFile(l.path)
	if err != nil {
		return Holder{}, false
	}
	var h Holder
	if json.Unmarshal(body, &h) != nil || h.Holder == "" {
		return Holder{}, false
	}
	return h, true
}
