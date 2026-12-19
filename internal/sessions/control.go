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

// gateCommand is what a Remote's key asks for. Its key opens no shell: sshd
// runs the gate in its place, and the gate reads these words.
const gateCommand = "devmachine-remote-gate 1 "

type gated struct{ remote.Client }

// Gated marks a connection whose key opens only the remote gate, so each
// call is sent as one of the gate's commands and not as a script.
func Gated(c remote.Client) remote.Client { return gated{c} }

func isGated(c remote.Client) bool {
	_, ok := c.(gated)
	return ok
}

// ErrBadFolder means a folder holds a line break, which no path needs and the
// gate reads as the end of the folder.
var ErrBadFolder = errors.New("a folder cannot hold a line break")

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
	if !ValidName(r.Name) || strings.HasPrefix(r.Name, ViewPrefix) {
		return ErrBadName
	}
	dir := strings.TrimSpace(r.Directory)
	if strings.ContainsAny(dir, "\r\n") {
		return ErrBadFolder
	}
	lines := []string{
		noTmux(),
		"tmux has-session -t " + exact(r.Name) + " 2>/dev/null && { echo " + existsSentinel + "; exit 0; }",
	}
	create := "tmux new-session -d -s " + quote(r.Name)
	if dir != "" {
		create += " -c " + remotePath(dir)
	}
	lines = append(lines, create+" || exit 1")
	command := strings.TrimSpace(r.Command)
	if command != "" {
		lines = append(lines, typeLines(r.Name, r.Command, true)...)
	}
	_, err := runOut(ctx, client, "starting the session", call{
		lines: lines, gate: "new " + r.Name, stdin: dir + "\n" + command,
	})
	return err
}

// Send types text into a session. With submit it also presses Return.
func Send(ctx context.Context, client remote.Client, name, text string, submit bool) error {
	if !ValidName(name) {
		return ErrBadName
	}
	lines := append([]string{noTmux(), missing(name)}, typeLines(name, text, submit)...)
	flag := "0"
	if submit {
		flag = "1"
	}
	_, err := runOut(ctx, client, "typing into the session", call{
		lines: lines, gate: "send " + name + " " + flag, stdin: text,
	})
	return err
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
	out, err := runOut(ctx, client, "reading the session", call{
		lines: script, gate: "screen " + name + " " + strconv.Itoa(lines),
	})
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
	_, err := runOut(ctx, client, "ending the session", call{
		lines: []string{noTmux(), missing(name), killViews(name), "tmux kill-session -t " + exact(name)},
		gate:  "kill " + name,
	})
	return err
}

// killViews ends the sessions streams read the session through. They share
// its windows, so while one is left the programs in them would outlive the
// session.
func killViews(name string) string {
	return `tmux list-sessions -F "#{session_name} #{session_group}" 2>/dev/null | while read -r s g; do ` +
		`case "$s" in ` + ViewPrefix + `*) [ "$g" = ` + quote(name) + ` ] && tmux kill-session -t "=$s";; esac; done`
}

func noTmux() string {
	return "command -v tmux >/dev/null 2>&1 || { echo " + noTmuxSentinel + "; exit 0; }"
}

func missing(name string) string {
	return "tmux has-session -t " + exact(name) + " 2>/dev/null || { echo " + notFoundSentinel + "; exit 0; }"
}

// typeLines pastes the text through a tmux buffer filled from a pipe: typed
// as an argument, tmux refuses anything over about 16 thousand characters.
// printf is the shell's own, so the text is never an argument of a program.
// -p pastes it bracketed when the program asked for that, so a coding agent
// takes several lines as one message. Return waits for the paste to settle.
func typeLines(name, text string, submit bool) []string {
	target := exact(name) + ":"
	lines := []string{
		"printf %s " + quote(text) + " | tmux load-buffer -b devmachine-remote-$$ - || exit 1",
		"tmux paste-buffer -p -d -b devmachine-remote-$$ -t " + target + " || exit 1",
	}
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

// call is one thing to do in a workspace, said both ways: as the script an
// ordinary login runs, and as the command a gated key may ask for.
type call struct {
	lines []string
	gate  string
	stdin string
}

// runOut sends the script on stdin: the account's login shell can be fish,
// which must never read the quoted values. A gated key sends the gate's
// command, with the text on stdin for the same reason.
func runOut(ctx context.Context, client remote.Client, doing string, c call) (string, error) {
	command, stdin := remote.ShellOnInput, strings.Join(c.lines, "\n")+"\n"
	if isGated(client) {
		command, stdin = gateCommand+c.gate, c.stdin
	}
	out, err := client.RunInput(ctx, command, strings.NewReader(stdin))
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
