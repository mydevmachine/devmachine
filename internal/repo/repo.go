package repo

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mydevmachine/devmachine/internal/config"
)

// run is the seam. Tests replace it; nothing else calls git.
var run = func(ctx context.Context, dir string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = strings.TrimSpace(stdout.String())
		}
		if message != "" {
			return stdout.String(), fmt.Errorf("%w: %s", err, message)
		}
		return stdout.String(), err
	}
	return stdout.String(), nil
}

// IsRepo says whether dir is already a git repository.
func IsRepo(dir string) bool {
	_, err := run(context.Background(), dir, "rev-parse", "--git-dir")
	return err == nil
}

// Init starts a repository with `main` as its first branch.
func Init(ctx context.Context, dir string) error {
	if _, err := run(ctx, dir, "init", "-q", "-b", "main"); err != nil {
		return fmt.Errorf("git init: %w", err)
	}
	return nil
}

// Tracked lists every path git already follows in dir.
func Tracked(ctx context.Context, dir string) ([]string, error) {
	out, err := run(ctx, dir, "ls-files")
	if err != nil {
		return nil, fmt.Errorf("git ls-files: %w", err)
	}
	return splitLines(out), nil
}

// Commit stages everything, refuses if anything unsafe is staged, and commits
// signed. A message with more than one line is refused before git ever sees
// it: the operator's own rule, and this is the CLI writing the commit.
//
// An index that matches HEAD is not a failure — `sync` writing the same
// config.yml twice is the normal case — so `git commit` reporting nothing to
// commit is swallowed rather than returned.
func Commit(ctx context.Context, dir, message string) error {
	if strings.Contains(message, "\n") {
		return fmt.Errorf("commit message has more than one line: %q", message)
	}

	if _, err := run(ctx, dir, "add", "-A"); err != nil {
		return fmt.Errorf("git add -A: %w", err)
	}

	staged, err := run(ctx, dir, "diff", "--cached", "--name-only")
	if err != nil {
		return fmt.Errorf("git diff --cached --name-only: %w", err)
	}

	// Nothing staged is nothing to commit, whatever words git would use for
	// it: they change with its language and with what else the folder holds.
	if strings.TrimSpace(staged) == "" {
		return nil
	}

	if unsafe := Unsafe(splitLines(staged)); len(unsafe) > 0 {
		// `git add -A` staged it before the guard looked. Leaving it there
		// protects this commit and arms the next one somebody types by hand.
		if _, err := run(ctx, dir, append([]string{"reset", "--"}, unsafe...)...); err != nil {
			return fmt.Errorf("unstaging %s: %w", strings.Join(unsafe, " "), err)
		}
		names := strings.Join(unsafe, " ")
		return fmt.Errorf(
			"refusing to commit %s: it must never reach this history\n"+
				"run `git rm --cached %s` — untracking does not remove it from a commit "+
				"that already has it, so rotate it too",
			names, names)
	}

	if leaked, err := privateInConfig(dir, splitLines(staged)); err != nil || len(leaked) > 0 {
		if _, rerr := run(ctx, dir, "reset", "--", config.FileName); rerr != nil {
			return fmt.Errorf("unstaging %s: %w", config.FileName, rerr)
		}
		if err != nil {
			return err
		}
		return fmt.Errorf("refusing to commit %s: the configuration is split, and it holds private fields (%s) that belong in %s",
			config.FileName, strings.Join(leaked, ", "), config.PrivateFileName)
	}

	// No -S. Whether a commit is signed is the operator's own git
	// configuration, and forcing it here breaks every machine that has no
	// signing key — which is most of them, including CI — while overriding a
	// setting that was never ours to override.
	if _, err := run(ctx, dir, "commit", "-m", message); err != nil {
		if strings.Contains(err.Error(), "nothing to commit") {
			return nil
		}
		return fmt.Errorf("git commit: %w", err)
	}
	return nil
}

// HasRemote returns the URL of the `origin` remote, or "" when there is none.
func HasRemote(ctx context.Context, dir string) (string, error) {
	out, err := run(ctx, dir, "remote", "get-url", "origin")
	if err != nil {
		if strings.Contains(err.Error(), "No such remote") {
			return "", nil
		}
		return "", fmt.Errorf("git remote get-url origin: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// AddRemote points `origin` at url.
func AddRemote(ctx context.Context, dir, url string) error {
	if _, err := run(ctx, dir, "remote", "add", "origin", url); err != nil {
		return fmt.Errorf("git remote add origin: %w", err)
	}
	return nil
}

// Push pushes the current branch to `origin`, and refuses without one: a push
// nobody asked for is worse than a push that has to be asked for twice.
func Push(ctx context.Context, dir string) error {
	remote, err := HasRemote(ctx, dir)
	if err != nil {
		return err
	}
	if remote == "" {
		return fmt.Errorf("there is no remote named origin: add one before pushing")
	}
	if _, err := run(ctx, dir, "push", "-u", "origin", "main"); err != nil {
		return fmt.Errorf("git push: %w", err)
	}
	return nil
}

func splitLines(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// privateInConfig lists the private fields a staged config.yml holds, in a
// configuration that keeps them in private.yml.
func privateInConfig(dir string, staged []string) ([]string, error) {
	if !config.IsSplit(dir) || !slices.Contains(staged, config.FileName) {
		return nil, nil
	}
	body, err := os.ReadFile(filepath.Join(dir, config.FileName))
	if err != nil {
		return nil, err
	}
	fields, err := config.PrivateFields(body)
	if err != nil {
		return nil, err
	}
	settings, err := config.LeakedSettings(dir, body)
	return append(fields, settings...), err
}
