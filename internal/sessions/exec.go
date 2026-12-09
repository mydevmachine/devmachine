package sessions

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/mydevmachine/devmachine/internal/remote"
)

const (
	exitSentinel = "@@EXIT@@"
	// MaxExecOutput is how much of a command's output is kept.
	MaxExecOutput = 1 << 20
	// MaxKeys is how many keys one call can press.
	MaxKeys = 32
)

// ErrBadKey means a key is not one a session can be sent.
var ErrBadKey = errors.New("not a key that can be pressed: use Enter, Escape, Tab, BTab, BSpace, Space, " +
	"Up, Down, Left, Right, Home, End, PageUp, PageDown, or C- and a letter")

var validKey = regexp.MustCompile(`^(Enter|Escape|Tab|BTab|BSpace|Space|Up|Down|Left|Right|Home|End|PageUp|PageDown|C-[a-z])$`)

// ValidKey says whether key is one Keys presses.
func ValidKey(key string) bool { return validKey.MatchString(key) }

// Keys presses keys in a session, by name: what text cannot say, such as
// Escape or Ctrl-C.
func Keys(ctx context.Context, client remote.Client, name string, keys []string) error {
	if !ValidName(name) {
		return ErrBadName
	}
	if len(keys) == 0 || len(keys) > MaxKeys {
		return fmt.Errorf("%w: press 1 to %d keys in one call", ErrBadKey, MaxKeys)
	}
	for _, k := range keys {
		if !ValidKey(k) {
			return fmt.Errorf("%w: %q", ErrBadKey, k)
		}
	}
	pressed := strings.Join(keys, " ")
	_, err := runOut(ctx, client, "pressing keys in the session", call{
		lines: []string{noTmux(), missing(name), "tmux send-keys -t " + exact(name) + ": " + pressed},
		gate:  "keys " + name + " " + pressed,
	})
	return err
}

// ExecResult is what a command printed and how it ended.
type ExecResult struct {
	Output   string `json:"output"`
	ExitCode int    `json:"exit_code"`
	// Truncated says the output was longer than MaxExecOutput and the rest
	// was dropped.
	Truncated bool `json:"truncated"`
}

// Exec runs one command in the account, outside any session, and returns
// what it printed and its exit code. It runs under the account's own login
// shell, so it finds what a session there finds.
func Exec(ctx context.Context, client remote.Client, command string) (ExecResult, error) {
	if strings.TrimSpace(command) == "" {
		return ExecResult{}, errors.New("no command to run")
	}
	out, err := runOut(ctx, client, "running the command", call{
		lines: execLines(quote(command)),
		gate:  "run",
		stdin: command,
	})
	if err != nil {
		return ExecResult{}, err
	}
	return parseExec(out)
}

// execLines keeps the exit code in a file because the output goes through a
// pipe that cuts it, and a pipe gives back only its last command's code.
func execLines(quoted string) []string {
	return []string{
		`t=$(mktemp) || exit 1`,
		`{ "${SHELL:-/bin/sh}" -lc ` + quoted + ` </dev/null 2>&1; echo $? >"$t"; } | head -c ` + strconv.Itoa(MaxExecOutput+1),
		`printf '\n` + exitSentinel + ` %s\n' "$(cat "$t")"`,
		`rm -f "$t"`,
	}
}

func parseExec(out string) (ExecResult, error) {
	marker := "\n" + exitSentinel + " "
	at := strings.LastIndex(out, marker)
	if at < 0 {
		return ExecResult{}, errors.New("the command's exit code did not come back")
	}
	body, code := out[:at], strings.TrimSpace(out[at+len(marker):])
	result := ExecResult{Output: body}
	if len(body) > MaxExecOutput {
		result.Output, result.Truncated = body[:MaxExecOutput], true
	}
	// No code means the command was cut off with its output, before it ended.
	if code == "" {
		result.ExitCode = -1
		return result, nil
	}
	n, err := strconv.Atoi(code)
	if err != nil {
		return ExecResult{}, fmt.Errorf("reading the exit code %q: %w", code, err)
	}
	result.ExitCode = n
	return result, nil
}
