package sessions

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/remote"
)

// shClient runs the script against a real tmux, on a server of its own so
// no session of the person running the tests is touched.
type shClient struct {
	fakeClient
	env []string
}

func (c *shClient) RunInput(ctx context.Context, command string, stdin io.Reader) (string, error) {
	words := strings.Fields(command)
	cmd := exec.CommandContext(ctx, words[0], words[1:]...)
	cmd.Stdin = stdin
	cmd.Env = c.env
	out, err := cmd.Output()
	return string(out), err
}

func realTmux(t *testing.T) *shClient {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "dm-tmux-")
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "TMUX_TMPDIR="+dir, "TMUX=")
	t.Cleanup(func() {
		kill := exec.Command("tmux", "kill-server")
		kill.Env = env
		_ = kill.Run()
		_ = os.RemoveAll(dir)
	})
	return &shClient{env: env}
}

func TestAgainstARealTmuxASessionIsStartedTypedIntoReadAndEnded(t *testing.T) {
	driveASession(t, realTmux(t))
}

// gateClient stands where sshd does for a gated key: whatever is asked for,
// it runs the gate, with the request in SSH_ORIGINAL_COMMAND.
type gateClient struct {
	shClient
	gate string
}

func (c *gateClient) ask(ctx context.Context, command string, stdin io.Reader) (string, error) {
	cmd := exec.CommandContext(ctx, "/bin/sh", c.gate)
	cmd.Stdin = stdin
	cmd.Env = append(append([]string{}, c.env...), "SSH_ORIGINAL_COMMAND="+command)
	out, err := cmd.Output()
	return string(out), err
}

func (c *gateClient) Run(ctx context.Context, command string) (string, error) {
	return c.ask(ctx, command, nil)
}

func (c *gateClient) RunInput(ctx context.Context, command string, stdin io.Reader) (string, error) {
	return c.ask(ctx, command, stdin)
}

// The gate lives in the packages repository. With a copy of it named in
// DEVMACHINE_REMOTE_GATE, this proves the two sides speak the same words.
func TestThroughTheRealGateASessionIsStartedTypedIntoReadAndEnded(t *testing.T) {
	gate := os.Getenv("DEVMACHINE_REMOTE_GATE")
	if gate == "" {
		t.Skip("DEVMACHINE_REMOTE_GATE names no gate script")
	}
	base := realTmux(t)
	c := Gated(&gateClient{shClient: *base, gate: gate})
	driveASession(t, c)

	found, err := Collect(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Name != "web-2" {
		t.Fatalf("the gate's list read as %+v", found)
	}
	// What the gate does not know never runs.
	if _, err := c.Run(context.Background(), "id"); err == nil {
		t.Fatal("the gate ran a command that is not its own")
	}
}

func driveASession(t *testing.T, c remote.Client) {
	t.Helper()
	ctx := context.Background()
	home := t.TempDir()

	if err := Create(ctx, c, CreateRequest{Name: "web", Directory: home, Command: "echo started-$((40+2))"}); err != nil {
		t.Fatal(err)
	}
	if err := Create(ctx, c, CreateRequest{Name: "web"}); !errors.Is(err, ErrExists) {
		t.Fatalf("a second session of the same name: %v", err)
	}
	// A name tmux would take as a prefix of "web-2" must still be its own session.
	if err := Create(ctx, c, CreateRequest{Name: "web-2"}); err != nil {
		t.Fatal(err)
	}
	if err := Send(ctx, c, "web", "echo \"it's quoted\" '$HOME-literal'; echo typed-$((1+1))", true); err != nil {
		t.Fatal(err)
	}
	if err := Send(ctx, c, "web", "echo never-$((7*6))", false); err != nil {
		t.Fatal(err)
	}

	var screen string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var err error
		if screen, err = Screen(ctx, c, "web", 0); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(screen, "typed-2") {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	for _, want := range []string{"started-42", "it's quoted $HOME-literal", "typed-2", "echo never-$((7*6))"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("the screen lacks %q:\n%s", want, screen)
		}
	}
	// Run, the shell would have worked the sum out.
	if strings.Contains(screen, "never-42") {
		t.Fatalf("the unsent text ran:\n%s", screen)
	}
	other, err := Screen(ctx, c, "web-2", 0)
	if err != nil || strings.Contains(other, "typed-2") {
		t.Fatalf("the text reached the other session (%v):\n%s", err, other)
	}

	if err := Kill(ctx, c, "web"); err != nil {
		t.Fatal(err)
	}
	if err := Kill(ctx, c, "web"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ending it twice: %v", err)
	}
	if _, err := Screen(ctx, c, "web", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reading an ended session: %v", err)
	}
	if err := Send(ctx, c, "web", "x", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("typing into an ended session: %v", err)
	}
	if _, err := Screen(ctx, c, "web-2", 0); err != nil {
		t.Fatalf("ending web took web-2 with it: %v", err)
	}
}

// A long prompt is the ordinary case for a coding agent, and tmux refuses
// one typed as an argument once it passes about 16 thousand characters.
func TestAgainstARealTmuxALongTextArrivesWhole(t *testing.T) {
	typeALongText(t, realTmux(t))
}

func TestThroughTheRealGateALongTextArrivesWhole(t *testing.T) {
	gate := os.Getenv("DEVMACHINE_REMOTE_GATE")
	if gate == "" {
		t.Skip("DEVMACHINE_REMOTE_GATE names no gate script")
	}
	typeALongText(t, Gated(&gateClient{shClient: *realTmux(t), gate: gate}))
}

func typeALongText(t *testing.T, c remote.Client) {
	t.Helper()
	ctx := context.Background()
	out := t.TempDir() + "/got"
	// Raw, so the reader takes the text as a program with its own screen does
	// and not a line at a time.
	if err := Create(ctx, c, CreateRequest{Name: "long", Command: "stty -icanon -echo; cat > " + out}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	text := strings.Repeat("0123456789", 20000)
	if err := Send(ctx, c, "long", text, false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if got, _ := os.ReadFile(out); string(got) == text {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	got, _ := os.ReadFile(out)
	t.Fatalf("%d of %d characters arrived", len(got), len(text))
}

func TestAgainstARealTmuxKeysStopACommandAndRunGivesItsOutputBack(t *testing.T) {
	keysAndRun(t, realTmux(t))
}

func TestThroughTheRealGateKeysStopACommandAndRunGivesItsOutputBack(t *testing.T) {
	gate := os.Getenv("DEVMACHINE_REMOTE_GATE")
	if gate == "" {
		t.Skip("DEVMACHINE_REMOTE_GATE names no gate script")
	}
	c := Gated(&gateClient{shClient: *realTmux(t), gate: gate})
	keysAndRun(t, c)
	if err := c.(gated).Client.(*gateClient).refused(t, "devmachine-remote-gate 1 keys web kill-server"); err != nil {
		t.Fatal(err)
	}
}

func (c *gateClient) refused(t *testing.T, command string) error {
	t.Helper()
	if _, err := c.Run(context.Background(), command); err == nil {
		return errors.New("the gate ran " + command)
	}
	return nil
}

func keysAndRun(t *testing.T, c remote.Client) {
	t.Helper()
	ctx := context.Background()
	if err := Create(ctx, c, CreateRequest{Name: "web", Command: "sleep 300; echo slept-$((1+1))"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if err := Keys(ctx, c, "web", []string{"C-c"}); err != nil {
		t.Fatal(err)
	}
	if err := Send(ctx, c, "web", "echo after-$((2+2))", true); err != nil {
		t.Fatal(err)
	}
	var screen string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		screen, _ = Screen(ctx, c, "web", 0)
		if strings.Contains(screen, "after-4") {
			break
		}
	}
	if !strings.Contains(screen, "after-4") {
		t.Fatalf("C-c did not give the prompt back:\n%s", screen)
	}
	if err := Keys(ctx, c, "gone", []string{"Enter"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("keys into no session: %v", err)
	}

	got, err := Exec(ctx, c, "echo \"it's out\"; echo err >&2; exit 7")
	if err != nil {
		t.Fatal(err)
	}
	if got.ExitCode != 7 || !strings.Contains(got.Output, "it's out") || !strings.Contains(got.Output, "err") {
		t.Fatalf("got %+v", got)
	}
	got, err = Exec(ctx, c, "yes 0123456789 | head -c 3000000")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Truncated || len(got.Output) != MaxExecOutput {
		t.Fatalf("a long output: truncated=%v len=%d", got.Truncated, len(got.Output))
	}
}
