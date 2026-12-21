package repo

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeRepo stands in for git: it never shells out, so a test proves what the
// package decided rather than what a real git binary happened to do.
type fakeRepo struct {
	dir     string
	calls   [][]string
	outputs map[string]string
	errs    map[string]error
}

// fakeGit installs the fake in place of the seam for the life of the test.
// outputs is keyed by the git subcommand and its arguments joined with a
// space, e.g. "diff --cached --name-only".
func fakeGit(t *testing.T, outputs map[string]string) *fakeRepo {
	t.Helper()
	g := &fakeRepo{dir: t.TempDir(), outputs: outputs, errs: map[string]error{}}

	old := run
	run = g.run
	t.Cleanup(func() { run = old })

	return g
}

func (g *fakeRepo) run(_ context.Context, _ string, args ...string) (string, error) {
	g.calls = append(g.calls, args)
	if err := g.errs[args[0]]; err != nil {
		return "", err
	}
	if out, ok := g.outputs[strings.Join(args, " ")]; ok {
		return out, nil
	}
	return "", nil
}

// lastCall returns the arguments of the most recent call to the named git
// subcommand, or nil when it was never called.
func (g *fakeRepo) lastCall(name string) []string {
	for i := len(g.calls) - 1; i >= 0; i-- {
		if g.calls[i][0] == name {
			return g.calls[i]
		}
	}
	return nil
}

func TestCommitRefusesWhenSomethingUnsafeIsStaged(t *testing.T) {
	// The guard refuses; it does not warn. A warning printed above a
	// successful commit is a warning nobody reads.
	git := fakeGit(t, map[string]string{
		"diff --cached --name-only": "config.yml\nkeys/id_ed25519\n",
	})

	err := Commit(context.Background(), git.dir, "chore: something")
	if err == nil {
		t.Fatal("it committed a private key")
	}
	if !strings.Contains(err.Error(), "keys/id_ed25519") {
		t.Fatalf("the error does not name the file: %v", err)
	}
	if slices.ContainsFunc(git.calls, func(c []string) bool { return c[0] == "commit" }) {
		t.Fatal("it reached git commit")
	}
}

func TestCommitLeavesSigningToTheOperatorAndStaysOnOneLine(t *testing.T) {
	// Whether a commit is signed is the operator's own git configuration.
	// Forcing -S here breaks every machine with no signing key — CI among
	// them — and overrides a setting that was never ours to override.
	git := fakeGit(t, map[string]string{"diff --cached --name-only": "config.yml\n"})
	if err := Commit(context.Background(), git.dir, "chore(config): add machine"); err != nil {
		t.Fatal(err)
	}

	args := git.lastCall("commit")
	if args == nil {
		t.Fatal("it never reached git commit")
	}
	if slices.Contains(args, "-S") {
		t.Fatalf("it forced a signature the operator did not ask for: %#v", args)
	}
	for _, a := range args {
		if strings.Contains(a, "\n") {
			t.Fatalf("the message has more than one line: %q", a)
		}
	}
}

func TestCommitSaysNothingWhenThereIsNothingToCommit(t *testing.T) {
	// `git commit` with an empty index exits 1. That is not a failure here —
	// `sync` writing the same config.yml twice is the normal case.
	git := fakeGit(t, map[string]string{"diff --cached --name-only": "config.yml\n"})
	git.errs["commit"] = errors.New("exit status 1: nothing to commit, working tree clean")
	if err := Commit(context.Background(), git.dir, "chore(config): add machine"); err != nil {
		t.Fatalf("an empty commit failed the caller: %v", err)
	}
}

func TestCommitReturnsAnyOtherFailure(t *testing.T) {
	git := fakeGit(t, map[string]string{"diff --cached --name-only": "config.yml\n"})
	git.errs["commit"] = errors.New("exit status 128: fatal: failed to write commit object")
	if err := Commit(context.Background(), git.dir, "chore(config): add machine"); err == nil {
		t.Fatal("a failed commit was taken for an empty one")
	}
}

// A real repository whose index cannot change: a nested repository it tracks
// holds a file of its own, which git add -A cannot stage. Git then says "no
// changes added to commit", in whatever language it speaks.
func TestCommitIsQuietWhenNothingCanBeStaged(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("LC_ALL", "C")
	dir := t.TempDir()
	sh := func(d string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", d, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	sh(dir, "init", "-q", "-b", "main")
	nested := filepath.Join(dir, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	sh(nested, "init", "-q", "-b", "main")
	sh(nested, "commit", "-q", "--allow-empty", "-m", "first")
	sh(dir, "add", "-A")
	sh(dir, "commit", "-q", "-m", "first")
	if err := os.WriteFile(filepath.Join(nested, "loose"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Commit(context.Background(), dir, "chore(config): nothing new"); err != nil {
		t.Fatalf("an empty commit failed the caller: %v", err)
	}
}

func TestCommitSkipsGitCommitWhenNothingIsStaged(t *testing.T) {
	git := fakeGit(t, nil)
	if err := Commit(context.Background(), git.dir, "chore(config): add machine"); err != nil {
		t.Fatal(err)
	}
	if git.lastCall("commit") != nil {
		t.Fatal("it ran git commit with nothing staged")
	}
}

func TestCommitRejectsAMultiLineMessage(t *testing.T) {
	git := fakeGit(t, nil)
	if err := Commit(context.Background(), git.dir, "chore: one\nchore: two"); err == nil {
		t.Fatal("it accepted a multi-line message")
	}
	if git.lastCall("commit") != nil {
		t.Fatal("it reached git commit with a bad message")
	}
}

func TestPushRefusesWithoutARemote(t *testing.T) {
	git := fakeGit(t, nil)
	git.errs["remote"] = errors.New("exit status 2: No such remote 'origin'")

	err := Push(context.Background(), git.dir)
	if err == nil {
		t.Fatal("it pushed with no remote configured")
	}
	if git.lastCall("push") != nil {
		t.Fatal("it reached git push")
	}
}

func TestPushPushesToOriginMain(t *testing.T) {
	git := fakeGit(t, map[string]string{
		"remote get-url origin": "git@github.com:alice/config.git\n",
	})

	if err := Push(context.Background(), git.dir); err != nil {
		t.Fatal(err)
	}
	args := git.lastCall("push")
	if args == nil || !slices.Contains(args, "origin") {
		t.Fatalf("it did not push to origin: %#v", args)
	}
}

func TestTrackedListsWhatGitFollows(t *testing.T) {
	git := fakeGit(t, map[string]string{
		"ls-files": "config.yml\npackages.lock\n",
	})

	got, err := Tracked(context.Background(), git.dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"config.yml", "packages.lock"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestCommitUnstagesWhatItRefused(t *testing.T) {
	// `git add -A` staged it before the guard looked. Refusing the commit and
	// leaving it staged protects this commit and arms the operator's next
	// one: they type `git commit`, and the key goes in.
	git := fakeGit(t, map[string]string{
		"diff --cached --name-only": "config.yml\nkeys/id_ed25519\n",
	})

	if err := Commit(t.Context(), git.dir, "chore: something"); err == nil {
		t.Fatal("it committed a private key")
	}

	if git.lastCall("reset") == nil {
		t.Fatalf("nothing was unstaged: %#v", git.calls)
	}
	if !slices.Contains(git.lastCall("reset"), "keys/id_ed25519") {
		t.Fatalf("the key is still staged: %#v", git.lastCall("reset"))
	}
}

func TestCommitRefusesASplitConfigYmlThatHoldsAPrivateField(t *testing.T) {
	git := fakeGit(t, map[string]string{"diff --cached --name-only": "config.yml\n"})
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(git.dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("config.yml", "machines:\n  - name: main\n    hosts: [203.0.113.10]\n")
	if err := Commit(context.Background(), git.dir, "chore: whole"); err != nil {
		t.Fatalf("a configuration that is not split was refused: %v", err)
	}
	write("private.yml", "format: 1\n")
	git.calls = nil
	err := Commit(context.Background(), git.dir, "chore: leak")
	if err == nil || !strings.Contains(err.Error(), "machines.main.hosts") {
		t.Fatalf("got %v", err)
	}
	if slices.ContainsFunc(git.calls, func(c []string) bool { return c[0] == "commit" }) {
		t.Fatal("it reached git commit")
	}
	if Unsafe([]string{"private.yml"}) == nil {
		t.Fatal("private.yml is not refused by path")
	}
}
