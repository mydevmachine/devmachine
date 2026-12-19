package sessions

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Stream stops the command the way the local client does: SIGTERM to its
// whole process group.
func (c *shClient) Stream(ctx context.Context, command string, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Env, cmd.Stdout, cmd.Stderr = c.env, stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second
	return cmd.Run()
}

func TestAgainstARealTmuxAReaderThatGoesAwayLeavesTheAccountsSessionsAlone(t *testing.T) {
	c := realTmux(t)
	keepAlive = time.Second
	t.Cleanup(func() { keepAlive = 15 * time.Second })
	c.tmux(t, "new-session", "-d", "-s", "work", "sh")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", followScript("work"))
	cmd.Env, cmd.Stdout = c.env, w
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	buf := make([]byte, 4096)
	if _, err := r.Read(buf); err != nil {
		t.Fatal(err)
	}
	// The reader is gone, as when the SSH connection to the machine drops:
	// nothing signals the script, and its next write breaks.
	r.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the stream did not notice its reader was gone")
	}
	time.Sleep(300 * time.Millisecond)
	list := c.tmux(t, "list-sessions", "-F", "#{session_name}")
	if strings.TrimSpace(list) != "work" {
		t.Fatalf("after the reader left, the sessions are:\n%s", list)
	}
}

func (c *shClient) tmux(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("tmux", args...)
	cmd.Env = c.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %v: %v: %s", args, err, out)
	}
	return string(out)
}

type frames struct {
	mu  sync.Mutex
	all []Frame
}

func (f *frames) add(fr Frame) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.all = append(f.all, fr)
	return nil
}

func (f *frames) wait(t *testing.T, what string, ok func([]Frame) bool) []Frame {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		got := append([]Frame(nil), f.all...)
		f.mu.Unlock()
		if ok(got) {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("waited for %s", what)
	return nil
}

func output(fs []Frame) string {
	var b bytes.Buffer
	for _, f := range fs {
		if f.Kind == FrameOutput {
			b.Write(f.Data)
		}
	}
	return b.String()
}

func screens(fs []Frame) int {
	n := 0
	for _, f := range fs {
		if f.Kind == FrameScreen {
			n++
		}
	}
	return n
}

func TestAgainstARealTmuxAStreamStartsFromTheScreenThenSendsWhatIsPrinted(t *testing.T) {
	c := realTmux(t)
	c.tmux(t, "new-session", "-d", "-s", "work", "-x", "80", "-y", "12", "sh")
	c.tmux(t, "set-option", "-w", "-t", "=work:", "monitor-bell", "on")
	c.tmux(t, "send-keys", "-t", "=work:", "echo before-$((1+1))", "Enter")
	time.Sleep(300 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	got := &frames{}
	done := make(chan error, 1)
	go func() { done <- Follow(ctx, c, "work", got.add) }()
	first := got.wait(t, "the screen", func(fs []Frame) bool { return len(fs) > 0 })[0]
	if first.Kind != FrameScreen || !strings.Contains(string(first.Data), "before-2") || first.Width != 80 || first.Height != 12 {
		t.Fatalf("the first frame is %s %dx%d %q", first.Kind, first.Width, first.Height, first.Data)
	}
	if list := c.tmux(t, "list-sessions", "-F", "#{session_name} #{session_attached}"); !strings.Contains(list, "work 0") {
		t.Fatalf("the followed session is attached:\n%s", list)
	}
	c.tmux(t, "send-keys", "-t", "=work:", "printf 'live-\\033[31mred\\033[0m\\a\\n'", "Enter")
	got.wait(t, "the output", func(fs []Frame) bool { return strings.Contains(output(fs), "live-\x1b[31mred\x1b[0m\a") })
	time.Sleep(200 * time.Millisecond)
	if alerts := c.tmux(t, "display", "-p", "-t", "=work:", "#{session_alerts}"); strings.TrimSpace(alerts) == "" {
		t.Fatal("the stream cleared the session's bell")
	}
	if strings.Contains(output(got.all), "before-2") {
		t.Fatal("output from before the screen came again")
	}
	sessions := c.tmux(t, "list-sessions", "-F", "#{session_name}")
	snap, err := Parse("@@NOW@@\n1\n@@SESSIONS@@\n" + c.tmux(t, "list-sessions", "-F", sessionFormat))
	if err != nil || len(snap.Sessions) != 1 || !strings.Contains(sessions, ViewPrefix) {
		t.Fatalf("the list shows %+v (err %v) of\n%s", snap.Sessions, err, sessions)
	}
	cancel()
	<-done
	deadline := time.Now().Add(3 * time.Second)
	for strings.Contains(c.tmux(t, "list-sessions", "-F", "#{session_name}"), ViewPrefix) {
		if time.Now().After(deadline) {
			t.Fatal("the stream's own session outlived it")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestAgainstARealTmuxAStreamSendsANewScreenWhenThePaneChanges(t *testing.T) {
	c := realTmux(t)
	c.tmux(t, "new-session", "-d", "-s", "work", "-x", "80", "-y", "12", "sh")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := &frames{}
	done := make(chan error, 1)
	go func() { done <- Follow(ctx, c, "work", got.add) }()
	got.wait(t, "the screen", func(fs []Frame) bool { return screens(fs) == 1 })
	c.tmux(t, "new-window", "-t", "=work:", "sh")
	c.tmux(t, "send-keys", "-t", "=work:", "echo second-$((2+2))", "Enter")
	got.wait(t, "the second window", func(fs []Frame) bool {
		return screens(fs) >= 2 && strings.Contains(output(fs)+string(fs[len(fs)-1].Data), "second-4")
	})
	cancel()
	<-done
}

func TestAgainstARealTmuxAStreamEndsWithItsSessionAndKillTakesItsViewsAlong(t *testing.T) {
	c := realTmux(t)
	c.tmux(t, "new-session", "-d", "-s", "work", "sh")
	got := &frames{}
	done := make(chan error, 1)
	go func() { done <- Follow(context.Background(), c, "work", got.add) }()
	got.wait(t, "the screen", func(fs []Frame) bool { return screens(fs) == 1 })
	if err := Kill(context.Background(), c, "work"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the stream ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream outlived its session")
	}
	cmd := exec.Command("tmux", "list-sessions")
	cmd.Env = c.env
	if out, _ := cmd.CombinedOutput(); strings.Contains(string(out), "work") || strings.Contains(string(out), ViewPrefix) {
		t.Fatalf("left behind:\n%s", out)
	}
}

func TestAStreamOfASessionThatIsNotThereSaysSo(t *testing.T) {
	c := realTmux(t)
	c.tmux(t, "new-session", "-d", "-s", "other", "sh")
	err := Follow(context.Background(), c, "work", func(Frame) error { return nil })
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if err := Follow(context.Background(), c, "bad name", func(Frame) error { return nil }); !errors.Is(err, ErrBadName) {
		t.Fatalf("got %v", err)
	}
}

func TestControlModeEscapesComeBackAsTheBytesTheyStandFor(t *testing.T) {
	if got := string(unescape([]byte(`a\033[0m\134b\015\012`))); got != "a\x1b[0m\\b\r\n" {
		t.Fatalf("got %q", got)
	}
}

func TestANameStreamsUseCannotBeTaken(t *testing.T) {
	if err := Create(context.Background(), &fakeClient{}, CreateRequest{Name: ViewPrefix + "1"}); !errors.Is(err, ErrBadName) {
		t.Fatalf("got %v", err)
	}
}

func TestAgainstARealTmuxAViewLeftBehindGoesWithTheNextStream(t *testing.T) {
	c := realTmux(t)
	c.tmux(t, "new-session", "-d", "-s", "work", "sh")
	c.tmux(t, "new-session", "-d", "-t", "=work", "-s", ViewPrefix+"1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := &frames{}
	go func() { _ = Follow(ctx, c, "work", got.add) }()
	got.wait(t, "the screen", func(fs []Frame) bool { return screens(fs) == 1 })
	if list := c.tmux(t, "list-sessions", "-F", "#{session_name}"); strings.Contains(list, ViewPrefix+"1\n") {
		t.Fatalf("the view left behind is still there:\n%s", list)
	}
}

func TestAgainstARealTmuxStoppingAStreamOverAndOverLeavesTheServerUp(t *testing.T) {
	c := realTmux(t)
	c.tmux(t, "new-session", "-d", "-s", "work", "sh")
	c.tmux(t, "send-keys", "-t", "=work:", "while :; do echo busy; sleep 0.01; done", "Enter")
	for range 15 {
		ctx, cancel := context.WithCancel(context.Background())
		got := &frames{}
		done := make(chan error, 1)
		go func() { done <- Follow(ctx, c, "work", got.add) }()
		got.wait(t, "output", func(fs []Frame) bool { return len(output(fs)) > 0 })
		cancel()
		<-done
	}
	c.tmux(t, "has-session", "-t", "=work")
}
