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

var (
	// ErrBadName means a session name holds a character tmux or the shell
	// would read as something else.
	ErrBadName = errors.New("a session name holds only letters, digits, _ and -")
	// ErrExists means the workspace already has a session with that name.
	ErrExists = errors.New("a session with that name already exists")
	// ErrNotFound means the workspace has no session with that name.
	ErrNotFound = errors.New("no session with that name")
)

const (
	existsSentinel   = "@@EXISTS@@"
	notFoundSentinel = "@@NOT_FOUND@@"
	// A coding agent reads text and Return that land together as a paste and
	// keeps the Return as a new line, so Return waits for the text to settle.
	submitSettle = "0.4"
	// DefaultScreenLines is how far back Screen reads when not told.
	DefaultScreenLines = 300
	// MaxScreenLines keeps one request from asking for a whole history.
	MaxScreenLines = 5000
)

var validName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ValidName says whether name can be a session's name.
func ValidName(name string) bool { return validName.MatchString(name) }

// CreateRequest is a session to start.
type CreateRequest struct {
	Name string
	// Directory is where the session starts; empty is the account's home.
	Directory string
	// Command is typed into the new session and sent, for example a coding
	// agent's name; empty leaves a shell.
	Command string
}

// Create starts a detached session and, when asked, types a first command in it.
func Create(ctx context.Context, client remote.Client, r CreateRequest) error {
	if !ValidName(r.Name) {
		return ErrBadName
	}
	lines := []string{
		noTmux(),
		"tmux has-session -t " + exact(r.Name) + " 2>/dev/null && { echo " + existsSentinel + "; exit 0; }",
	}
	create := "tmux new-session -d -s " + quote(r.Name)
	if dir := strings.TrimSpace(r.Directory); dir != "" {
		create += " -c " + remotePath(dir)
	}
	lines = append(lines, create+" || exit 1")
	if strings.TrimSpace(r.Command) != "" {
		lines = append(lines, typeLines(r.Name, r.Command, true)...)
	}
	return run(ctx, client, "starting the session", lines)
}

// Send types text into a session. With submit it also presses Return.
func Send(ctx context.Context, client remote.Client, name, text string, submit bool) error {
	if !ValidName(name) {
		return ErrBadName
	}
	lines := append([]string{noTmux(), missing(name)}, typeLines(name, text, submit)...)
	return run(ctx, client, "typing into the session", lines)
}

// Screen reads what a session shows, reaching lines back into its history.
func Screen(ctx context.Context, client remote.Client, name string, lines int) (string, error) {
	if !ValidName(name) {
		return "", ErrBadName
	}
	if lines <= 0 {
		lines = DefaultScreenLines
	}
	lines = min(lines, MaxScreenLines)
	script := []string{
		noTmux(), missing(name),
		"tmux -u capture-pane -p -S -" + strconv.Itoa(lines) + " -t " + exact(name) + ":",
	}
	out, err := runOut(ctx, client, "reading the session", script)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(out, "\n"), nil
}

// Kill ends a session and every program in it.
func Kill(ctx context.Context, client remote.Client, name string) error {
	if !ValidName(name) {
		return ErrBadName
	}
	return run(ctx, client, "ending the session", []string{
		noTmux(), missing(name), "tmux kill-session -t " + exact(name),
	})
}

func noTmux() string {
	return "command -v tmux >/dev/null 2>&1 || { echo " + noTmuxSentinel + "; exit 0; }"
}

func missing(name string) string {
	return "tmux has-session -t " + exact(name) + " 2>/dev/null || { echo " + notFoundSentinel + "; exit 0; }"
}

// typeLines uses -l so tmux does not read typed text such as Up or C-c as a
// key name; Return goes in a second, non-literal send-keys.
func typeLines(name, text string, submit bool) []string {
	target := exact(name) + ":"
	lines := []string{"tmux send-keys -t " + target + " -l -- " + quote(text)}
	if submit {
		lines = append(lines, "sleep "+submitSettle, "tmux send-keys -t "+target+" Enter")
	}
	return lines
}

// exact is a tmux target that names one session: without the = tmux takes a
// name as a prefix, and "web" would reach "web-2".
func exact(name string) string { return quote("=" + name) }

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// remotePath keeps ~ for the remote shell to expand and quotes the rest.
func remotePath(path string) string {
	switch {
	case path == "~":
		return `"$HOME"`
	case strings.HasPrefix(path, "~/"):
		return `"$HOME"/` + quote(path[2:])
	default:
		return quote(path)
	}
}

func run(ctx context.Context, client remote.Client, doing string, lines []string) error {
	_, err := runOut(ctx, client, doing, lines)
	return err
}

// runOut sends the script on stdin: the account's login shell can be fish,
// which must never read the quoted values.
func runOut(ctx context.Context, client remote.Client, doing string, lines []string) (string, error) {
	out, err := client.RunInput(ctx, remote.ShellOnInput, strings.NewReader(strings.Join(lines, "\n")+"\n"))
	if err != nil {
		return "", fmt.Errorf("%s: %w", doing, err)
	}
	switch strings.TrimSpace(out) {
	case noTmuxSentinel:
		return "", ErrTmuxMissing
	case existsSentinel:
		return "", ErrExists
	case notFoundSentinel:
		return "", ErrNotFound
	}
	return out, nil
}
