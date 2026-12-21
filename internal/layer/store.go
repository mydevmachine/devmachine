package layer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/mydevmachine/devmachine/internal/auth"
)

// FileName is the layer a hub or a device holds, in its state directory.
const FileName = "private-layer.json"

// Store is the copy a hub or a device holds.
type Store struct {
	path string
	mu   sync.Mutex
}

// Open is the store in a state directory.
func Open(stateDir string) *Store { return &Store{path: filepath.Join(stateDir, FileName)} }

// BaseFileName is the layer a computer's private.yml was made from, kept in
// the configuration's cache folder. Losing it loses nothing but the ability
// to tell which side changed a field.
const BaseFileName = "private-base.json"

// OpenBase is the base in a configuration's directory.
func OpenBase(configDir string) *Store {
	return &Store{path: filepath.Join(configDir, "cache", BaseFileName)}
}

// Set replaces what the store holds, whatever it was. The caller verified l.
func (s *Store) Set(l Layer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.write(l)
}

// Held is the layer in the store, or nil.
func (s *Store) Held() (*Layer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

func (s *Store) read() (*Layer, error) {
	body, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", s.path, err)
	}
	var l Layer
	if err := json.Unmarshal(body, &l); err != nil {
		return nil, fmt.Errorf("reading %s: %w", s.path, err)
	}
	return &l, nil
}

// Put takes a layer that a principal in devices signed and that follows the
// one held. The one already held is taken again without a change.
func (s *Store) Put(l Layer, devices auth.File) error {
	if err := l.Verify(devices); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	held, err := s.read()
	if err != nil {
		return err
	}
	switch {
	case held == nil || l.Follows(*held) || errors.Is(held.Verify(devices), ErrNotPrincipal):
		// What a principal signed before it was removed gives way to anything
		// a trusted one signs: otherwise it would hold the layer for good.
		return s.write(l)
	case held.Hash() == l.Hash():
		return nil
	case held.Follows(l):
		return ErrOlder
	}
	return ErrConflict
}

// Adopt is Put for a copy another hub holds. Two versions made apart, while
// the hubs could not reach each other, are settled the same way on every hub:
// the higher version stays, and then the smaller hash. The device that made
// the other one finds out the next time it asks. It says whether the store
// changed.
func (s *Store) Adopt(l Layer, devices auth.File) (bool, error) {
	if err := l.Verify(devices); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	held, err := s.read()
	if err != nil {
		return false, err
	}
	if held != nil && !Newer(l, *held) && !errors.Is(held.Verify(devices), ErrNotPrincipal) {
		return false, nil
	}
	return true, s.write(l)
}

// Newer says whether a is the one to keep of two copies.
func Newer(a, b Layer) bool {
	if a.Version != b.Version {
		return a.Version > b.Version
	}
	return a.Hash() < b.Hash()
}

func (s *Store) write(l Layer) error {
	body, err := json.Marshal(l)
	if err != nil {
		return fmt.Errorf("encoding the private layer: %w", err)
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("writing %s: %w", s.path, err)
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(s.path)+".*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", s.path, err)
	}
	defer func() { _ = os.Remove(f.Name()) }()
	// CreateTemp makes the file 0600, and the rename keeps that.
	_, err = f.Write(body)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), s.path)
	}
	if err != nil {
		return fmt.Errorf("writing %s: %w", s.path, err)
	}
	return nil
}
