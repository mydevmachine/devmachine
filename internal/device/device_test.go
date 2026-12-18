package device

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirPrefersTheEnvironment(t *testing.T) {
	t.Setenv(EnvVar, "/state/here")
	t.Setenv("XDG_STATE_HOME", "/xdg")
	dir, err := Dir()
	if err != nil || dir != "/state/here" {
		t.Fatalf("Dir() = %q, %v; want /state/here", dir, err)
	}
}

func TestDirFallsBackToXDGThenHome(t *testing.T) {
	t.Setenv(EnvVar, "")
	t.Setenv("XDG_STATE_HOME", "/xdg")
	if dir, _ := Dir(); dir != "/xdg/devmachine" {
		t.Fatalf("Dir() = %q; want /xdg/devmachine", dir)
	}
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "/Users/alice")
	if dir, _ := Dir(); dir != "/Users/alice/.local/state/devmachine" {
		t.Fatalf("Dir() = %q; want the home fallback", dir)
	}
}

func TestLoadWithoutAFileIsTheZeroState(t *testing.T) {
	s, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "" || s.Self != nil {
		t.Fatalf("Load() = %+v; want the zero state", s)
	}
}

func TestSaveThenLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	self := "bob-mac"
	if err := Save(dir, State{Name: "bob-mac", Self: &self}); err != nil {
		t.Fatal(err)
	}
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "bob-mac" || s.Self == nil || *s.Self != "bob-mac" {
		t.Fatalf("Load() = %+v", s)
	}
	info, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v; want 0600", info.Mode().Perm())
	}
}

func TestAnExplicitlyEmptySelfIsKept(t *testing.T) {
	dir := t.TempDir()
	none := ""
	if err := Save(dir, State{Self: &none}); err != nil {
		t.Fatal(err)
	}
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Self == nil || *s.Self != "" {
		t.Fatalf("Self = %v; want an explicit empty value", s.Self)
	}
}

func TestKeyIsMadeOnceAndReused(t *testing.T) {
	dir := t.TempDir()
	first, err := Key(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Key(dir)
	if err != nil {
		t.Fatal(err)
	}
	if string(first.PublicKey().Marshal()) != string(second.PublicKey().Marshal()) {
		t.Fatal("a second call made a new key")
	}
	info, err := os.Stat(filepath.Join(dir, KeyFileName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key mode %v; want 0600", info.Mode().Perm())
	}
	line, err := PublicKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(line, "ssh-ed25519 ") {
		t.Fatalf("PublicKey() = %q", line)
	}
}
