package repo

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var (
	// ErrRejected means the remote refused a push that was not a fast-forward:
	// somebody else pushed first.
	ErrRejected = errors.New("the remote refused the push: somebody else pushed first")
	// ErrDiverged means this clone and its remote each have commits the other lacks.
	ErrDiverged = errors.New("this clone and its remote have each moved on: resolve it by hand")
	// ErrDirty means the working tree holds changes nobody committed.
	ErrDirty = errors.New("the configuration has changes nobody committed")
)

// Step is what one round of keeping in step did.
type Step struct {
	Pulled int
	Pushed int
}

// Clean says whether the tracked files match HEAD. A file git does not track
// is left out: it neither blocks a fast-forward nor goes in a commit of
// CommitFiles.
func Clean(ctx context.Context, dir string) (bool, error) {
	out, err := run(ctx, dir, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return false, fmt.Errorf("git status: %w", err)
	}
	return strings.TrimSpace(out) == "", nil
}

// Distance fetches and counts the commits HEAD has that its upstream lacks,
// and the other way round.
func Distance(ctx context.Context, dir string) (ahead, behind int, err error) {
	if _, err := run(ctx, dir, "fetch", "-q", "origin"); err != nil {
		return 0, 0, fmt.Errorf("git fetch: %w", err)
	}
	out, err := run(ctx, dir, "rev-list", "--left-right", "--count", "HEAD...@{u}")
	if err != nil {
		return 0, 0, fmt.Errorf("comparing with the remote: %w", err)
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("comparing with the remote: unexpected %q", out)
	}
	ahead, _ = strconv.Atoi(fields[0])
	behind, _ = strconv.Atoi(fields[1])
	return ahead, behind, nil
}

// InStep pulls what the remote has when that is a fast-forward over a clean
// tree, and pushes what this clone has when the remote has nothing new.
func InStep(ctx context.Context, dir string) (Step, error) {
	ahead, behind, err := Distance(ctx, dir)
	if err != nil {
		return Step{}, err
	}
	switch {
	case ahead > 0 && behind > 0:
		return Step{}, ErrDiverged
	case behind > 0:
		clean, err := Clean(ctx, dir)
		if err != nil {
			return Step{}, err
		}
		if !clean {
			return Step{}, ErrDirty
		}
		if _, err := run(ctx, dir, "merge", "-q", "--ff-only", "@{u}"); err != nil {
			return Step{}, fmt.Errorf("git merge --ff-only: %w", err)
		}
		return Step{Pulled: behind}, nil
	case ahead > 0:
		if err := PushHead(ctx, dir); err != nil {
			return Step{}, err
		}
		return Step{Pushed: ahead}, nil
	}
	return Step{}, nil
}

// PushHead pushes the current branch to its upstream.
func PushHead(ctx context.Context, dir string) error {
	if _, err := run(ctx, dir, "push", "-q", "origin", "HEAD"); err != nil {
		if strings.Contains(err.Error(), "rejected") || strings.Contains(err.Error(), "fetch first") ||
			strings.Contains(err.Error(), "non-fast-forward") {
			return ErrRejected
		}
		return fmt.Errorf("git push: %w", err)
	}
	return nil
}

// DropLastCommit takes back the last commit and its changes. Only for a
// commit this clone just made over a clean tree.
func DropLastCommit(ctx context.Context, dir string) error {
	if _, err := run(ctx, dir, "reset", "-q", "--hard", "HEAD~1"); err != nil {
		return fmt.Errorf("git reset: %w", err)
	}
	return nil
}

// ErrNothingToCommit means the named files already match HEAD.
var ErrNothingToCommit = errors.New("nothing to commit")

// CommitFiles commits only the named files, whatever else the tree holds. It
// returns ErrNothingToCommit when they match HEAD, so a caller never takes
// back a commit it did not make.
func CommitFiles(ctx context.Context, dir, message string, files ...string) error {
	if strings.Contains(message, "\n") {
		return fmt.Errorf("commit message has more than one line: %q", message)
	}
	if unsafe := Unsafe(files); len(unsafe) > 0 {
		return fmt.Errorf("refusing to commit %s: it must never reach this history", strings.Join(unsafe, " "))
	}
	if _, err := run(ctx, dir, append([]string{"add", "--"}, files...)...); err != nil {
		return fmt.Errorf("git add: %w", err)
	}
	// diff --quiet exits 0 when the staged files match HEAD.
	if _, err := run(ctx, dir, append([]string{"diff", "--cached", "--quiet", "--"}, files...)...); err == nil {
		return ErrNothingToCommit
	}
	if _, err := run(ctx, dir, append([]string{"commit", "-q", "-m", message, "--"}, files...)...); err != nil {
		return fmt.Errorf("git commit: %w", err)
	}
	return nil
}
