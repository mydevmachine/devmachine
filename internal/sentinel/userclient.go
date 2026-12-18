package sentinel

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/mydevmachine/devmachine/internal/remote"
)

var errNoUpload = errors.New("a sentinel does not receive uploads")

// asUser runs every command as one account, the way an SSH login as that
// account would: a sentinel runs as root and answers for every workspace on
// its machine, each under its own account.
type asUser struct {
	base remote.Client
	user string
}

// AsUser returns a client whose commands run as user, through sudo. When the
// sentinel already runs as that user, the commands run directly.
func AsUser(base remote.Client, user, current string) remote.Client {
	if user == "" || user == current {
		return base
	}
	return asUser{base: base, user: user}
}

// loginShell runs $1 in the account's own shell with -c, as sshd does for a
// command: zsh reads ~/.zshenv that way, which is where a Mac account gets
// the PATH to MacPorts or Homebrew. An account without a usable shell gets
// bash.
const loginShell = `s=$(getent passwd "$(id -un)" 2>/dev/null | cut -d: -f7); ` +
	`[ -n "$s" ] || s=$(dscl . -read "/Users/$(id -un)" UserShell 2>/dev/null | sed 's/^UserShell: //'); ` +
	`case "$s" in *nologin|*false|"") s=/bin/bash ;; esac; [ -x "$s" ] || s=/bin/bash; ` +
	`cd ~ && exec "$s" -c "$1"`

func (c asUser) wrap(command string) string {
	return "sudo -n -H -u " + quote(c.user) + " -- /bin/sh -c " + quote(loginShell) + " sh " + quote(command)
}

func (c asUser) Run(ctx context.Context, command string) (string, error) {
	return c.base.Run(ctx, c.wrap(command))
}

func (c asUser) RunInput(ctx context.Context, command string, stdin io.Reader) (string, error) {
	return c.base.RunInput(ctx, c.wrap(command), stdin)
}

func (c asUser) Stream(ctx context.Context, command string, stdout, stderr io.Writer) error {
	return c.base.Stream(ctx, c.wrap(command), stdout, stderr)
}

func (c asUser) Upload(context.Context, string, io.Reader) error { return errNoUpload }

func (c asUser) Close() error { return nil }

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
