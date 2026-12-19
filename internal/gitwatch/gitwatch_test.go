package gitwatch

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "core.fsmonitor=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func watcherOf(repos ...Repo) *Watcher {
	clock := time.Unix(1_800_000_000, 0)
	return &Watcher{Rescan: time.Hour, Now: func() time.Time { return clock }, Find: func(context.Context) []Repo { return repos }}
}

func TestACommitMovesHeadIndexAndRefs(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600)
	git(t, dir, "add", "a.txt")
	git(t, dir, "commit", "-q", "-m", "first")
	w := watcherOf(Repo{Path: dir, Owner: "alice"})
	if got := w.Pass(context.Background()); len(got) != 0 {
		t.Fatalf("the first pass moved %v", got)
	}
	if got := w.Pass(context.Background()); len(got) != 0 {
		t.Fatalf("nothing happened and %v moved", got)
	}
	time.Sleep(10 * time.Millisecond)
	_ = os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b"), 0o600)
	git(t, dir, "add", "b.txt")
	got := w.Pass(context.Background())
	if len(got) != 1 || strings.Join(got[0].Changed, ",") != "index" {
		t.Fatalf("staging moved %v", got)
	}
	time.Sleep(10 * time.Millisecond)
	git(t, dir, "commit", "-q", "-m", "second")
	got = w.Pass(context.Background())
	if len(got) != 1 || got[0].Owner != "alice" || !strings.Contains(strings.Join(got[0].Changed, ","), "head") {
		t.Fatalf("a commit moved %v", got)
	}
	time.Sleep(10 * time.Millisecond)
	git(t, dir, "checkout", "-q", "-b", "feature")
	got = w.Pass(context.Background())
	if len(got) != 1 || !strings.Contains(strings.Join(got[0].Changed, ","), "head") {
		t.Fatalf("a branch switch moved %v", got)
	}
}

func TestALinkedWorktreeIsWatchedThroughItsOwnHead(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "first")
	linked := filepath.Join(t.TempDir(), "linked")
	git(t, dir, "worktree", "add", "-q", "-b", "side", linked)
	w := watcherOf(Repo{Path: linked})
	w.Pass(context.Background())
	time.Sleep(10 * time.Millisecond)
	git(t, linked, "commit", "-q", "--allow-empty", "-m", "on the side")
	if got := w.Pass(context.Background()); len(got) != 1 || !strings.Contains(strings.Join(got[0].Changed, ","), "head") {
		t.Fatalf("a commit in the worktree moved %v", got)
	}
}

func TestRootsFindsEachRepositoryOnceFromAnyFolderInIt(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	sub := filepath.Join(dir, "src", "pkg")
	_ = os.MkdirAll(sub, 0o755)
	got := Roots([]Repo{{Path: sub, Owner: "a"}, {Path: dir, Owner: "a"}, {Path: t.TempDir()}, {Path: "relative"}})
	if len(got) != 1 || got[0].Path != dir {
		t.Fatalf("got %+v", got)
	}
}

func TestUnderTmuxFindsTheProcessesOfItsPanes(t *testing.T) {
	got := UnderTmux("1 0 root launchd\n100 1 alice /opt/local/bin/tmux\n101 100 alice -zsh\n102 101 alice node\n200 1 bob -zsh\n")
	if len(got) != 2 || got["101"] != "alice" || got["102"] != "alice" {
		t.Fatalf("got %v", got)
	}
}

func TestAGitFileThatIsAFIFOOrADeviceIsRefusedWithoutWaiting(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, ".git"), 0o600); err != nil {
		t.Skip(err)
	}
	done := make(chan bool, 1)
	go func() { _, ok := Marks(dir); done <- ok }()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("a FIFO counted as a repository")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reading a FIFO .git hung")
	}
	other := t.TempDir()
	_ = os.Symlink("/dev/zero", filepath.Join(other, ".git"))
	if _, ok := Marks(other); ok {
		t.Fatal("/dev/zero counted as a repository")
	}
}

func TestAGitFileCannotSendTheWatcherToAFolderItsOwnerDoesNotOwn(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root owns /")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := Marks(dir); ok {
		t.Fatal("a .git file sent the watcher to /")
	}
}

func TestAMarkThatCannotBeReadKeepsTheRepositorysLastOne(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "first")
	w := watcherOf(Repo{Path: dir})
	w.Pass(context.Background())
	_ = os.Rename(filepath.Join(dir, ".git"), filepath.Join(dir, ".git-away"))
	w.Pass(context.Background())
	_ = os.Rename(filepath.Join(dir, ".git-away"), filepath.Join(dir, ".git"))
	time.Sleep(10 * time.Millisecond)
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "second")
	if got := w.Pass(context.Background()); len(got) != 1 {
		t.Fatalf("the commit after a failed read moved %v", got)
	}
}

func TestOneAccountsPanesCannotPushAnothersRepositoriesOut(t *testing.T) {
	var dirs []Repo
	for range MaxRepos + 10 {
		d := t.TempDir()
		_ = os.Mkdir(filepath.Join(d, ".git"), 0o700)
		dirs = append(dirs, Repo{Path: d, Owner: "aaa"})
	}
	mine := t.TempDir()
	_ = os.Mkdir(filepath.Join(mine, ".git"), 0o700)
	got := Roots(append(dirs, Repo{Path: mine, Owner: "zzz"}))
	found := false
	for _, r := range got {
		found = found || r.Path == mine
	}
	if !found || len(got) != MaxPerOwner+1 {
		t.Fatalf("kept %d, zzz's repository kept: %v", len(got), found)
	}
}
