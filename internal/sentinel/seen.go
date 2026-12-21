package sentinel

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
)

// seenPruneAt is the size past which the kept changes are rewritten without
// those out of time.
const seenPruneAt = 1 << 20

// seenChanges is the replay guard for device-signed changes, kept on disk
// so a restart cannot run one twice. A change is out of time 2×MaxSkew
// after it arrived: its signature was at most MaxSkew from then, and is
// refused once it is MaxSkew from now.
type seenChanges struct {
	path  string
	guard *auth.ReplayGuard
	err   error
	mu    sync.Mutex
}

// loadSeen reads path. Any failure but a missing file is kept, and every
// change is refused while it stands: a guard that forgot what ran would let
// it run again.
func loadSeen(path string, now time.Time) *seenChanges {
	s := &seenChanges{path: path, guard: &auth.ReplayGuard{}}
	if path == "" {
		return s
	}
	s.err = s.prune(now)
	return s
}

// prune reloads the file into a new guard and rewrites it without what is
// out of time. Callers hold mu, or own s.
func (s *seenChanges) prune(now time.Time) error {
	body, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading the changes already run: %w", err)
	}
	guard := &auth.ReplayGuard{}
	var kept bytes.Buffer
	scan := bufio.NewScanner(bytes.NewReader(body))
	for scan.Scan() {
		at, key, ok := strings.Cut(scan.Text(), "\t")
		seconds, err := strconv.ParseInt(at, 10, 64)
		if !ok || err != nil || now.Sub(time.Unix(seconds, 0)) > 2*auth.MaxSkew {
			continue
		}
		guard.Fresh(key, time.Unix(seconds, 0))
		kept.WriteString(scan.Text() + "\n")
	}
	if err := scan.Err(); err != nil {
		return fmt.Errorf("reading the changes already run: %w", err)
	}
	if err := writeSynced(s.path, kept.Bytes()); err != nil {
		return fmt.Errorf("rewriting the changes already run: %w", err)
	}
	s.guard = guard
	return nil
}

// fresh says key was not run yet, and keeps it as run, on disk first.
func (s *seenChanges) fresh(key string, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return false, s.err
	}
	if !s.guard.Fresh(key, now) {
		return false, nil
	}
	if s.path == "" {
		return true, nil
	}
	if err := appendSynced(s.path, fmt.Sprintf("%d\t%s\n", now.Unix(), key)); err != nil {
		return false, err
	}
	if info, err := os.Stat(s.path); err == nil && info.Size() > seenPruneAt {
		if err := s.prune(now); err != nil {
			s.err = err
		}
	}
	return true, nil
}

// freshRead says a read's key was not seen yet, and remembers it in memory
// only. A session's screen polled every second would otherwise sync the file
// every second, and a read replayed after a restart shows a screen again
// without changing anything. A key a change used is still refused, and a
// file that could not be read refuses changes, not reads.
func (s *seenChanges) freshRead(key string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.guard.Fresh(key, now)
}

func appendSynced(path, line string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if _, err := f.WriteString(line); err != nil {
		_ = f.Truncate(info.Size())
		return err
	}
	return f.Sync()
}

func writeSynced(path string, body []byte) error {
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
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
	return os.Rename(tmp, path)
}
