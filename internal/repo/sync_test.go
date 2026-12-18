package repo

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// twoClones returns two clones of one bare remote, each with one commit.
func twoClones(t *testing.T) (string, string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	t.Setenv("GIT_AUTHOR_NAME", "alice")
	t.Setenv("GIT_AUTHOR_EMAIL", "alice@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "alice")
	t.Setenv("GIT_COMMITTER_EMAIL", "alice@example.com")
	root := t.TempDir()
	bare := filepath.Join(root, "origin.git")
	git(t, root, "init", "-q", "--bare", "-b", "main", bare)
	a := filepath.Join(root, "a")
	git(t, root, "clone", "-q", bare, a)
	write(t, a, "config.yml", "machines: []\n")
	git(t, a, "add", "-A")
	git(t, a, "commit", "-q", "-m", "first")
	git(t, a, "push", "-q", "-u", "origin", "main")
	b := filepath.Join(root, "b")
	git(t, root, "clone", "-q", bare, b)
	return a, b
}

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func commit(t *testing.T, dir, name, body string) {
	t.Helper()
	write(t, dir, name, body)
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "change "+name)
}

func TestInStepPushesThenTheOtherClonePulls(t *testing.T) {
	a, b := twoClones(t)
	ctx := context.Background()
	commit(t, a, "auth.yml", "devices: []\n")
	if s, err := InStep(ctx, a); err != nil || s.Pushed != 1 {
		t.Fatalf("a: %+v, %v", s, err)
	}
	if s, err := InStep(ctx, b); err != nil || s.Pulled != 1 {
		t.Fatalf("b: %+v, %v", s, err)
	}
	if _, err := os.Stat(filepath.Join(b, "auth.yml")); err != nil {
		t.Fatal("b never got the file")
	}
	if s, err := InStep(ctx, b); err != nil || s != (Step{}) {
		t.Fatalf("a second round did something: %+v, %v", s, err)
	}
}

func TestInStepRefusesADivergedOrDirtyClone(t *testing.T) {
	a, b := twoClones(t)
	ctx := context.Background()
	commit(t, a, "one.yml", "1\n")
	if _, err := InStep(ctx, a); err != nil {
		t.Fatal(err)
	}
	write(t, b, "config.yml", "edited by hand\n")
	if _, err := InStep(ctx, b); !errors.Is(err, ErrDirty) {
		t.Fatalf("a dirty clone: %v", err)
	}
	git(t, b, "checkout", "-q", "--", "config.yml")
	commit(t, b, "two.yml", "2\n")
	if _, err := InStep(ctx, b); !errors.Is(err, ErrDiverged) {
		t.Fatalf("a diverged clone: %v", err)
	}
	if err := PushHead(ctx, b); !errors.Is(err, ErrRejected) {
		t.Fatalf("a push over a newer remote: %v", err)
	}
}
