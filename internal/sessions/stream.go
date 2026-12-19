package sessions

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/remote"
)

// ViewPrefix starts the name of the session a stream reads through. It
// shares the windows of the session it follows, so the session itself stays
// detached: attaching to it would clear its bell, the sign an agent waits.
const ViewPrefix = "_devmachine-view-"

// ErrNoStream means the way the machine is reached cannot hold a stream
// open, so the caller reads the screen instead.
var ErrNoStream = errors.New("this machine cannot stream a session this way: read its screen instead")

// Frame kinds a stream sends.
const (
	// FrameScreen is the whole visible screen, ready to feed a terminal that
	// starts from nothing: what follows is written on top of it.
	FrameScreen = "screen"
	// FrameOutput is what the session printed, as it printed it.
	FrameOutput = "output"
)

// Frame is one piece of a stream. Width and height come with a screen.
type Frame struct {
	Kind   string `json:"kind"`
	Data   []byte `json:"data"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// keepAlive is how often the stream asks tmux for a line it ignores: a
// stream whose reader is gone then fails to write, and ends, even when the
// session prints nothing.
var keepAlive = 15 * time.Second

// restartEvery is the least time between two restarts, when the session's
// window or layout keeps changing.
const restartEvery = 250 * time.Millisecond

// errMoved ends one attachment: the session shows another pane, or its pane
// changed size, so the stream starts again from a new screen.
var errMoved = errors.New("the session moved to another pane")

// errCutOff is tmux's output ending without its %exit: the way to the
// machine broke, or the stream was stopped.
var errCutOff = errors.New("the stream was cut off")

// Follow sends the session's screen, then what it prints, until the session
// ends, ctx is done or send fails. When the session shows another pane or
// its pane changes size, it sends a new screen and goes on.
func Follow(ctx context.Context, client remote.Client, name string, send func(Frame) error) error {
	if !ValidName(name) {
		return ErrBadName
	}
	if isGated(client) {
		return ErrNoStream
	}
	for {
		start := time.Now()
		err := followOnce(ctx, client, name, send)
		if !errors.Is(err, errMoved) {
			return err
		}
		if wait := restartEvery - time.Since(start); wait > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
		}
	}
}

func followOnce(ctx context.Context, client remote.Client, name string, send func(Frame) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pr, pw := io.Pipe()
	stop := context.AfterFunc(ctx, func() { pr.CloseWithError(ctx.Err()) })
	defer stop()
	done := make(chan error, 1)
	go func() {
		err := client.Stream(ctx, followScript(name), pw, io.Discard)
		pw.CloseWithError(io.EOF)
		done <- err
	}()
	err := readControl(bufio.NewReaderSize(pr, 64<<10), send)
	stopped := ctx.Err() != nil
	cancel()
	pr.CloseWithError(io.ErrClosedPipe)
	streamErr := <-done
	if errors.Is(err, errCutOff) {
		err = nil
		if streamErr != nil && !stopped {
			err = fmt.Errorf("following the session: %w", streamErr)
		}
	}
	return err
}

// followScript starts a session of its own in the followed session's group,
// attached in control mode from the start. The script kills it when it ends,
// a signal included: tmux 3.4 crashes, every session with it, when
// destroy-unattached ends such a session as its client goes. A view left by
// a script killed outright is swept by the next stream once its process is
// gone.
// The screen is asked for first; tmux answers in order, so output printed
// before the answer is already on that screen. tmux reads its commands from
// a FIFO a background loop keeps open, which also asks for a line now and
// then, so a reader that is gone shows as a write that fails.
//
// In control mode the tmux server writes to the client's output itself, and
// a write to a broken pipe ends the whole server, every session of the
// account with it. So tmux writes to cat, which is never gone before it:
// when cat cannot write on, the script tells tmux to detach and drains what
// is left. Stopping the stream signals its whole process group; the reading
// side ignores the signal and ends when tmux does, at the end of its output.
// The name is checked, so it is safe inline.
func followScript(name string) string {
	// A checked name holds no quote or space, and the script is already
	// inside single quotes.
	target := "=" + name + ":"
	body := strings.Join([]string{
		noTmux(),
		"tmux has-session -t =" + name + " 2>/dev/null || { echo " + notFoundSentinel + "; exit 0; }",
		// A view no client is attached to was left by a stream stopped before
		// tmux took its first commands; a live one is attached from the start.
		`tmux list-sessions -F "#{session_attached} #{session_name}" 2>/dev/null | while read -r a s; do`,
		`  case "$s" in ` + ViewPrefix + `*) p="${s#` + ViewPrefix + `}"; [ "$a" = 0 ] && { [ "$p" = "$$" ] || ! kill -0 "$p" 2>/dev/null; } && tmux kill-session -t "=$s";; esac; done`,
		`d=$(mktemp -d) || exit 1`,
		`trap "rm -rf \"$d\"; tmux kill-session -t \"=` + ViewPrefix + `$$\" 2>/dev/null" EXIT`,
		`trap "exit 0" TERM INT HUP`,
		`f="$d/in"`,
		`mkfifo "$f" || { rm -rf "$d"; exit 1; }`,
		`{ trap "" PIPE`,
		`  echo "display -p -t ` + target + ` \"#{session_id} #{window_id} #{pane_id} #{cursor_x} #{cursor_y} #{pane_width} #{pane_height}\""`,
		`  echo "capture-pane -p -e -t ` + target + `"`,
		`  while sleep ` + strconv.Itoa(int(keepAlive/time.Second)) + `; do echo "display -p ok" || break; done`,
		`  rm -rf "$d"; } > "$f" 2>/dev/null &`,
		"tmux -u -C new-session -t =" + name + ` -s "` + ViewPrefix + `$$" -f ignore-size < "$f" |`,
		`  { trap "" TERM INT HUP; cat || { echo detach-client 1<>"$f"; exec cat >/dev/null; }; }`,
	}, "\n")
	return "sh -c '" + body + "'"
}

// readControl turns tmux's control mode into frames. The first two answers
// to the script's commands are where the followed pane is and what it
// shows; output before the second answer is in it, output after goes on top.
func readControl(r *bufio.Reader, send func(Frame) error) error {
	var (
		answers           int
		inBlock, ours     bool
		block             [][]byte
		session, window   string
		pane              string
		cursorX, cursorY  int
		width, height     int
		pending           []byte
		started, sentOnce bool
	)
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		f := Frame{Kind: FrameOutput, Data: pending}
		pending = nil
		return send(f)
	}
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			if !started {
				return errors.New("following the session: tmux ended before it answered")
			}
			if ferr := flush(); ferr != nil {
				return ferr
			}
			if errors.Is(err, io.EOF) {
				return errCutOff
			}
			return err
		}
		line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
		if !started {
			switch string(line) {
			case noTmuxSentinel:
				return ErrTmuxMissing
			case notFoundSentinel:
				return ErrNotFound
			}
		}
		if inBlock {
			if bytes.HasPrefix(line, []byte("%end ")) || bytes.HasPrefix(line, []byte("%error ")) {
				inBlock = false
				if !ours {
					continue
				}
				answers++
				switch answers {
				case 1:
					fields := strings.Fields(string(bytes.Join(block, nil)))
					if len(fields) != 7 || bytes.HasPrefix(line, []byte("%error ")) {
						return fmt.Errorf("following the session: tmux said %q", bytes.Join(block, []byte(" ")))
					}
					session, window, pane = fields[0], fields[1], fields[2]
					cursorX, _ = strconv.Atoi(fields[3])
					cursorY, _ = strconv.Atoi(fields[4])
					width, _ = strconv.Atoi(fields[5])
					height, _ = strconv.Atoi(fields[6])
				case 2:
					if bytes.HasPrefix(line, []byte("%error ")) {
						return fmt.Errorf("following the session: tmux said %q", bytes.Join(block, []byte(" ")))
					}
					if err := send(Frame{Kind: FrameScreen, Data: screenBytes(block, cursorX, cursorY), Width: width, Height: height}); err != nil {
						return err
					}
					sentOnce = true
				}
				continue
			}
			if ours && answers < 2 {
				block = append(block, append([]byte(nil), line...))
			}
			continue
		}
		switch {
		case bytes.HasPrefix(line, []byte("%begin ")):
			started = true
			inBlock, block = true, nil
			// The third number is 1 for a command this client sent, 0 for the
			// attach itself.
			fields := strings.Fields(string(line))
			ours = len(fields) == 4 && fields[3] == "1"
		case bytes.HasPrefix(line, []byte("%output ")):
			rest := line[len("%output "):]
			sp := bytes.IndexByte(rest, ' ')
			if sp < 0 || !sentOnce || string(rest[:sp]) != pane {
				continue
			}
			pending = append(pending, unescape(rest[sp+1:])...)
			if len(pending) >= 32<<10 || r.Buffered() == 0 {
				if err := flush(); err != nil {
					return err
				}
			}
		case bytes.HasPrefix(line, []byte("%exit")):
			if err := flush(); err != nil {
				return err
			}
			return nil
		case sentOnce && moved(string(line), session, window):
			if err := flush(); err != nil {
				return err
			}
			return errMoved
		}
	}
}

// moved says a notification changes which pane the session shows, or that
// pane's size.
func moved(line, session, window string) bool {
	f := strings.Fields(line)
	if len(f) < 2 {
		return false
	}
	switch f[0] {
	case "%session-window-changed":
		return f[1] == session
	case "%window-pane-changed", "%layout-change", "%window-close", "%unlinked-window-close":
		return f[1] == window
	}
	return false
}

// screenBytes draws a captured screen on a cleared terminal and puts the
// cursor back where the pane has it.
func screenBytes(lines [][]byte, x, y int) []byte {
	var b bytes.Buffer
	b.WriteString("\x1b[0m\x1b[H\x1b[2J")
	for i, l := range lines {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.Write(l)
	}
	fmt.Fprintf(&b, "\x1b[0m\x1b[%d;%dH", y+1, x+1)
	return b.Bytes()
}

// unescape undoes control mode's escaping: tmux writes a byte below 32, and
// the backslash, as a backslash and three octal digits.
func unescape(s []byte) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && isOctal(s[i+1]) && isOctal(s[i+2]) && isOctal(s[i+3]) {
			out = append(out, (s[i+1]-'0')<<6|(s[i+2]-'0')<<3|(s[i+3]-'0'))
			i += 3
			continue
		}
		out = append(out, s[i])
	}
	return out
}

func isOctal(c byte) bool { return c >= '0' && c <= '7' }
