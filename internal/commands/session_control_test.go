package commands

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/remote"
)

// scriptRemote records the script sent on stdin and answers with out.
type scriptRemote struct {
	fakeRemote
	scripts *[]string
}

func (s scriptRemote) RunInput(_ context.Context, _ string, stdin io.Reader) (string, error) {
	b, _ := io.ReadAll(stdin)
	*s.scripts = append(*s.scripts, string(b))
	return s.out, s.err
}

func scripted(t *testing.T, user, out string, err error) *[]string {
	t.Helper()
	scripts := &[]string{}
	dialByUser(t, map[string]remote.Client{user: scriptRemote{fakeRemote{out: out, err: err}, scripts}}, nil)
	return scripts
}

func sessionsDir(t *testing.T) string {
	t.Helper()
	return configWith(t, sessionsConfig)
}

func TestSessionsNewStartsTheSessionInTheWorkspace(t *testing.T) {
	scripts := scripted(t, "alice", "", nil)
	out, err := execute(t, "--config", sessionsDir(t), "sessions", "new", "alice", "checkout", "--dir", "~/dev", "--command", "claude")
	if err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains(out, "Started checkout in alice.") {
		t.Fatalf("got %q", out)
	}
	if len(*scripts) != 1 || !strings.Contains((*scripts)[0], `tmux new-session -d -s 'checkout' -c "$HOME"/'dev'`) ||
		!strings.Contains((*scripts)[0], "printf %s 'claude' |") {
		t.Fatalf("scripts: %v", *scripts)
	}
}

func TestSessionsNewAnswersJSON(t *testing.T) {
	scripted(t, "alice", "", nil)
	out, err := execute(t, "--config", sessionsDir(t), "--format", "json", "sessions", "new", "alice", "checkout")
	if err != nil {
		t.Fatal(err, out)
	}
	var got sessionRef
	if err := json.Unmarshal([]byte(out), &got); err != nil || got != (sessionRef{Workspace: "alice", Name: "checkout"}) {
		t.Fatalf("got %q (%v)", out, err)
	}
}

func TestSessionsNewSaysWhenTheNameIsTaken(t *testing.T) {
	scripted(t, "alice", "@@EXISTS@@\n", nil)
	_, err := execute(t, "--config", sessionsDir(t), "sessions", "new", "alice", "checkout")
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("got %v", err)
	}
}

func TestSessionsSendTypesAndSubmits(t *testing.T) {
	scripts := scripted(t, "alice", "", nil)
	if out, err := execute(t, "--config", sessionsDir(t), "sessions", "send", "alice", "checkout", "run the tests"); err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains((*scripts)[0], "printf %s 'run the tests' |") || !strings.Contains((*scripts)[0], "Enter") {
		t.Fatalf("script: %s", (*scripts)[0])
	}
	if out, err := execute(t, "--config", sessionsDir(t), "sessions", "send", "alice", "checkout", "draft", "--no-enter"); err != nil {
		t.Fatal(err, out)
	}
	if strings.Contains((*scripts)[1], "Enter") {
		t.Fatalf("Return was pressed: %s", (*scripts)[1])
	}
}

func TestSessionsSendReadsADashFromStandardInput(t *testing.T) {
	scripts := scripted(t, "alice", "", nil)
	cmd := NewRootCmd()
	cmd.SetIn(strings.NewReader("first line\nsecond line\n"))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--config", sessionsDir(t), "sessions", "send", "alice", "checkout", "-"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains((*scripts)[0], "'first line\nsecond line'") {
		t.Fatalf("script: %s", (*scripts)[0])
	}
}

func TestSessionsScreenPrintsTheScreen(t *testing.T) {
	scripts := scripted(t, "alice", "$ make test\nok\n", nil)
	out, err := execute(t, "--config", sessionsDir(t), "sessions", "screen", "alice", "checkout", "--lines", "50")
	if err != nil {
		t.Fatal(err, out)
	}
	if out != "$ make test\nok\n" {
		t.Fatalf("got %q", out)
	}
	if !strings.Contains((*scripts)[0], "-S -50 ") {
		t.Fatalf("script: %s", (*scripts)[0])
	}
	out, err = execute(t, "--config", sessionsDir(t), "--format", "json", "sessions", "screen", "alice", "checkout")
	if err != nil {
		t.Fatal(err, out)
	}
	var got struct{ Workspace, Name, Screen string }
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Screen != "$ make test\nok" || got.Name != "checkout" {
		t.Fatalf("got %q (%v)", out, err)
	}
}

func TestSessionsKillEndsItAndSaysWhenThereIsNone(t *testing.T) {
	scripts := scripted(t, "alice", "", nil)
	out, err := execute(t, "--config", sessionsDir(t), "sessions", "kill", "alice", "checkout")
	if err != nil || !strings.Contains(out, "Ended checkout in alice.") {
		t.Fatal(err, out)
	}
	if !strings.Contains((*scripts)[0], "tmux kill-session -t '=checkout'") {
		t.Fatalf("script: %s", (*scripts)[0])
	}
	scripted(t, "alice", "@@NOT_FOUND@@\n", nil)
	if _, err := execute(t, "--config", sessionsDir(t), "sessions", "kill", "alice", "checkout"); err == nil ||
		!strings.Contains(err.Error(), "no session with that name") {
		t.Fatalf("got %v", err)
	}
}

func TestSessionControlRefusesAWorkspaceThatIsNotConfigured(t *testing.T) {
	dialByUser(t, nil, nil)
	_, err := execute(t, "--config", sessionsDir(t), "sessions", "kill", "carol", "checkout")
	if err == nil || !strings.Contains(err.Error(), `no workspace named "carol"`) {
		t.Fatalf("got %v", err)
	}
}

func TestSessionControlPassesOnAMachineThatDoesNotAnswer(t *testing.T) {
	dialByUser(t, nil, map[string]error{"alice": errors.New("no address answered")})
	_, err := execute(t, "--config", sessionsDir(t), "sessions", "screen", "alice", "checkout")
	if err == nil || !strings.Contains(err.Error(), "no address answered") {
		t.Fatalf("got %v", err)
	}
}
