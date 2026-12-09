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
	c := realTmux(t)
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
