package sessions

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// scriptClient records the script it was sent on stdin and answers with out.
type scriptClient struct {
	fakeClient
	command string
	script  string
	out     string
	err     error
}

func (c *scriptClient) RunInput(_ context.Context, command string, stdin io.Reader) (string, error) {
	b, _ := io.ReadAll(stdin)
	c.command, c.script = command, string(b)
	return c.out, c.err
}

func TestCreateStartsADetachedSessionInTheFolderAndTypesTheCommand(t *testing.T) {
	c := &scriptClient{}
	err := Create(context.Background(), c, CreateRequest{Name: "checkout", Directory: "~/dev/acme web", Command: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if c.command != "/bin/sh -s" {
		t.Fatalf("the script must go on stdin, away from the login shell: %q", c.command)
	}
	for _, want := range []string{
		`tmux new-session -d -s 'checkout' -c "$HOME"/'dev/acme web'`,
		`tmux send-keys -t '=checkout': -l -- 'claude'`,
		`tmux send-keys -t '=checkout': Enter`,
	} {
		if !strings.Contains(c.script, want) {
			t.Fatalf("script lacks %q:\n%s", want, c.script)
		}
	}
}

func TestCreateWithoutACommandLeavesAShell(t *testing.T) {
	c := &scriptClient{}
	if err := Create(context.Background(), c, CreateRequest{Name: "checkout"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c.script, "send-keys") {
		t.Fatalf("nothing was to be typed:\n%s", c.script)
	}
}

func TestANameThatIsNotPlainIsRefusedBeforeAnythingRuns(t *testing.T) {
	c := &scriptClient{}
	for _, name := range []string{"", "a b", "a;b", "a'b", "a:b", "a.b", "$(x)"} {
		if err := Create(context.Background(), c, CreateRequest{Name: name}); !errors.Is(err, ErrBadName) {
			t.Fatalf("%q: got %v", name, err)
		}
		if err := Send(context.Background(), c, name, "x", true); !errors.Is(err, ErrBadName) {
			t.Fatalf("%q: got %v", name, err)
		}
		if _, err := Screen(context.Background(), c, name, 0); !errors.Is(err, ErrBadName) {
			t.Fatalf("%q: got %v", name, err)
		}
		if err := Kill(context.Background(), c, name); !errors.Is(err, ErrBadName) {
			t.Fatalf("%q: got %v", name, err)
		}
	}
	if c.script != "" {
		t.Fatalf("a refused name still ran: %s", c.script)
	}
}

func TestTheSentinelsBecomeErrors(t *testing.T) {
	cases := map[string]error{
		"@@NO_TMUX@@\n":   ErrTmuxMissing,
		"@@EXISTS@@\n":    ErrExists,
		"@@NOT_FOUND@@\n": ErrNotFound,
	}
	for out, want := range cases {
		c := &scriptClient{out: out}
		if err := Create(context.Background(), c, CreateRequest{Name: "a"}); !errors.Is(err, want) {
			t.Fatalf("%q: got %v, want %v", out, err, want)
		}
	}
}

func TestSendQuotesTheTextAndOnlySubmitsWhenAsked(t *testing.T) {
	c := &scriptClient{}
	if err := Send(context.Background(), c, "checkout", "it's `done`; rm -rf $HOME", false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.script, `-l -- 'it'\''s `+"`done`"+`; rm -rf $HOME'`) {
		t.Fatalf("the text was not quoted whole:\n%s", c.script)
	}
	if strings.Contains(c.script, "Enter") {
		t.Fatalf("Return was pressed without being asked:\n%s", c.script)
	}
	if err := Send(context.Background(), c, "checkout", "go", true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.script, "sleep 0.4\ntmux send-keys -t '=checkout': Enter") {
		t.Fatalf("Return must wait for the text to settle:\n%s", c.script)
	}
}

func TestScreenReadsBackTheLinesAskedWithinTheCap(t *testing.T) {
	c := &scriptClient{out: "line one\nline two\n\n\n"}
	got, err := Screen(context.Background(), c, "checkout", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got != "line one\nline two" {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(c.script, "capture-pane -p -S -300 -t '=checkout':") {
		t.Fatalf("default reach is wrong:\n%s", c.script)
	}
	if _, err := Screen(context.Background(), c, "checkout", 999999); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.script, "-S -5000 ") {
		t.Fatalf("the cap did not hold:\n%s", c.script)
	}
}

func TestKillNamesExactlyOneSession(t *testing.T) {
	c := &scriptClient{}
	if err := Kill(context.Background(), c, "web"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.script, "tmux kill-session -t '=web'") {
		t.Fatalf("script:\n%s", c.script)
	}
}

func TestAFailedRunSaysWhatItWasDoing(t *testing.T) {
	c := &scriptClient{err: errors.New("boom")}
	err := Kill(context.Background(), c, "web")
	if err == nil || !strings.Contains(err.Error(), "ending the session: boom") {
		t.Fatalf("got %v", err)
	}
}
