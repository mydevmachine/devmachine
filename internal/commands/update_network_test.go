package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/provision"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/sessions"
)

// networkMachine plays one machine for the network step: the binary the hub
// and sentinel share, the one kept before it, and the version each service
// runs, which only changes when the service restarts.
type networkMachine struct {
	mu       sync.Mutex
	binary   string
	previous string
	hub      bool
	sentinel bool
	hubRuns  string
	sentRuns string
	// staged is the version an install puts in place.
	staged string
	// sentinelStuck keeps the sentinel on what it ran before a restart.
	sentinelStuck bool
	// sessionsError is what the hub answers for the workspace bob.
	sessionsError *sessionsError
	ran           []string
}

func (m *networkMachine) Run(_ context.Context, command string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ran = append(m.ran, command)
	b := sentinelQuote(sentinelBinary)
	switch {
	case command == remote.UnameCommand:
		return "Linux\n", nil
	case command == layoutScript:
		flag := func(v bool) int {
			if v {
				return 1
			}
			return 0
		}
		return fmt.Sprintf("kernel=Linux\nversion=%s\nprevious=%s\nhub=%d\nsentinel=%d\n",
			m.binary, m.previous, flag(m.hub), flag(m.sentinel)), nil
	case command == "set -e; cp -p "+b+" "+b+".previous":
		m.previous = m.binary
		return "", nil
	case strings.Contains(command, "-m 0755 ") && strings.Contains(command, ".new"):
		m.binary = m.staged
		return "", nil
	case command == b+" version | head -n 1":
		return m.binary + "\n", nil
	case strings.Contains(command, ".previous ]; mv -f"):
		if m.previous == "" {
			return "", fmt.Errorf("exit status 1")
		}
		m.binary, m.previous = m.previous, m.binary
		return "", nil
	case command == "systemctl restart devmachine-hub":
		m.hubRuns = m.binary
		return "", nil
	case command == "systemctl restart devmachine-sentinel":
		if !m.sentinelStuck {
			m.sentRuns = m.binary
		}
		return "", nil
	case command == "mktemp -d":
		return "/tmp/fixture\n", nil
	}
	return "ID=ubuntu\n", nil
}

func (m *networkMachine) RunInput(ctx context.Context, command string, _ io.Reader) (string, error) {
	return m.Run(ctx, command)
}

func (m *networkMachine) Stream(ctx context.Context, command string, stdout, _ io.Writer) error {
	out, err := m.Run(ctx, command)
	_, _ = io.WriteString(stdout, out)
	return err
}

func (m *networkMachine) Upload(context.Context, string, io.Reader) error { return nil }
func (m *networkMachine) Close() error                                    { return nil }

func (m *networkMachine) commands() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.ran...)
}

// networkWorld is a configuration with one machine, main, whose hub is in
// hub.yml at a fake hub that answers from the machine's state, and a device
// key to ask it with.
type networkWorld struct {
	dir     string
	machine *networkMachine
	binary  string
	hubURL  string
}

func newNetworkWorld(t *testing.T, m *networkMachine) networkWorld {
	t.Helper()
	runningVersion(t, "0.7.18")
	stubLatestCLI(t, "v0.7.18", nil)
	t.Cleanup(stubLatestPackagesRelease(t, "v16"))
	dir := pinnedConfig(t, "v16")
	writeCommandFile(t, filepath.Join(dir, "config.yml"), mustRead(t, filepath.Join(dir, "config.yml"))+
		"workspaces:\n  - name: alice\n  - name: bob\n")
	dialing(t, m)
	t.Cleanup(swap(&provisionerFor, func(remote.Client) provision.Provisioner { return &machineRuns{} }))
	withSkillsHome(t, t.TempDir())
	terminal(t, false)
	t.Cleanup(swap(&layoutWait, 200*time.Millisecond))
	t.Cleanup(swap(&layoutPause, 10*time.Millisecond))

	state := t.TempDir()
	t.Setenv(device.EnvVar, state)
	if _, err := device.Key(state); err != nil {
		t.Fatal(err)
	}

	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		switch r.URL.Path {
		case "/v1/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": m.hubRuns})
		case "/v1/machines":
			_ = json.NewEncoder(w).Encode(map[string]any{"machines": []map[string]any{{"name": "main", "online": m.sentRuns != "", "sentinel_version": m.sentRuns}}})
		case "/v1/sessions":
			// The type the real hub answers with, so the two cannot drift.
			ws := sessionsWorkspace{Name: r.URL.Query().Get("workspace"), Machine: "main", Sessions: []sessions.Session{}}
			if ws.Name == "bob" {
				ws.Error = m.sessionsError
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"workspaces": []sessionsWorkspace{ws}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hub.Close)
	writeCommandFile(t, filepath.Join(dir, hubFileName), "format: 1\nhubs:\n  - name: main-hub\n    address: "+hub.URL+
		"\n    key: ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOr/bUdjFgX6ZaTh2BpC2rClDsFUD2a3CNWtHq+DTKlb\n    since: 2026-12-18T00:00:00Z\n")

	binary := filepath.Join(t.TempDir(), "devmachine")
	writeCommandFile(t, binary, "#!/bin/sh\n")
	return networkWorld{dir: dir, machine: m, binary: binary, hubURL: hub.URL}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func indexOf(t *testing.T, commands []string, want string) int {
	t.Helper()
	for i, c := range commands {
		if c == want {
			return i
		}
	}
	t.Fatalf("%q never ran; ran:\n%s", want, strings.Join(commands, "\n---\n"))
	return -1
}

func TestUpdateUpgradesTheHubThenTheSentinelAndProvesEachAnswers(t *testing.T) {
	m := &networkMachine{binary: "0.7.17", hub: true, sentinel: true, hubRuns: "0.7.17", sentRuns: "0.7.17", staged: "0.7.18"}
	w := newNetworkWorld(t, m)

	out, err := execute(t, "--config", w.dir, "update", "--skip-cli", "--yes", "--binary", w.binary)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "main (hub and sentinel): upgrade 0.7.17 → 0.7.18") {
		t.Fatalf("the plan does not say what changes:\n%s", out)
	}
	ran := m.commands()
	kept := indexOf(t, ran, "set -e; cp -p "+sentinelQuote(sentinelBinary)+" "+sentinelQuote(sentinelBinary)+".previous")
	hub := indexOf(t, ran, "systemctl restart devmachine-hub")
	sentinel := indexOf(t, ran, "systemctl restart devmachine-sentinel")
	if kept >= hub || hub >= sentinel {
		t.Fatalf("want the previous kept, then the hub, then the sentinel; got %d %d %d", kept, hub, sentinel)
	}
	if m.binary != "0.7.18" || m.previous != "0.7.17" || m.hubRuns != "0.7.18" || m.sentRuns != "0.7.18" {
		t.Fatalf("machine state %+v", m)
	}
	assertSummary(t, out, "network", "updated")
	assertSummary(t, out, "network", "1 upgraded")
}

func TestUpdatePutsThePreviousVersionBackWhenTheSentinelDoesNotAnswer(t *testing.T) {
	m := &networkMachine{binary: "0.7.17", hub: true, sentinel: true, hubRuns: "0.7.17", sentRuns: "0.7.17", staged: "0.7.18", sentinelStuck: true}
	w := newNetworkWorld(t, m)

	out, err := execute(t, "--config", w.dir, "update", "--skip-cli", "--yes", "--binary", w.binary)
	if err == nil || !strings.Contains(err.Error(), "network failed") {
		t.Fatalf("want the network step to fail; got %v\n%s", err, out)
	}
	if m.binary != "0.7.17" || m.hubRuns != "0.7.17" {
		t.Fatalf("the machine did not keep the version it had: %+v", m)
	}
	if !strings.Contains(out, "kept the previous version") || !strings.Contains(out, "did not answer as 0.7.18") {
		t.Fatalf("the failure is not explained:\n%s", out)
	}
}

func TestUpdateUpgradesAMachineWithAWorkspaceWithoutTmux(t *testing.T) {
	m := &networkMachine{binary: "0.7.17", hub: true, sentinel: true, hubRuns: "0.7.17", sentRuns: "0.7.17", staged: "0.7.18",
		sessionsError: &sessionsError{Kind: kindTmuxMissing, Message: "tmux is not installed on this machine"}}
	w := newNetworkWorld(t, m)

	out, err := execute(t, "--config", w.dir, "update", "--skip-cli", "--yes", "--binary", w.binary)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if m.binary != "0.7.18" || m.sentRuns != "0.7.18" {
		t.Fatalf("machine state %+v", m)
	}
}

func TestUpdatePutsThePreviousVersionBackWhenAWorkspaceCannotBeReached(t *testing.T) {
	m := &networkMachine{binary: "0.7.17", hub: true, sentinel: true, hubRuns: "0.7.17", sentRuns: "0.7.17", staged: "0.7.18",
		sessionsError: &sessionsError{Kind: "other", Message: "the account did not answer"}}
	w := newNetworkWorld(t, m)

	out, err := execute(t, "--config", w.dir, "update", "--skip-cli", "--yes", "--binary", w.binary)
	if err == nil || !strings.Contains(out, "listing the sessions of bob: the account did not answer") {
		t.Fatalf("want the workspace's error; got %v\n%s", err, out)
	}
	if m.binary != "0.7.17" {
		t.Fatalf("the machine did not keep the version it had: %+v", m)
	}
}

func TestUpdateAsksOnceAndChangesNothingWithoutAnAnswer(t *testing.T) {
	m := &networkMachine{binary: "0.7.17", hub: true, sentinel: true, hubRuns: "0.7.17", sentRuns: "0.7.17", staged: "0.7.18"}
	w := newNetworkWorld(t, m)

	out, err := execute(t, "--config", w.dir, "update", "--skip-cli", "--binary", w.binary)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if m.binary != "0.7.17" {
		t.Fatalf("a machine changed with no answer: %+v", m)
	}
	assertSummary(t, out, "network", "not applied; run `devmachine --config "+w.dir+" update --skip-cli --binary "+w.binary+"`")
}

func TestUpdateCheckPrintsThePlanAsJSONAndTouchesNothing(t *testing.T) {
	m := &networkMachine{binary: "0.7.17", hub: true, sentinel: true, hubRuns: "0.7.17", sentRuns: "0.7.17", staged: "0.7.18"}
	w := newNetworkWorld(t, m)

	out, _, err := executeSplit(t, "--config", w.dir, "--format", "json", "update", "--check", "--binary", w.binary)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got checkResult
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(got.Machines) != 1 {
		t.Fatalf("%+v", got)
	}
	l := got.Machines[0]
	if l.Machine != "main" || l.Plan != layoutUpgrade || l.From != "0.7.17" || l.To != "0.7.18" || !l.Hub || !l.Sentinel {
		t.Fatalf("%+v", l)
	}
	for _, c := range m.commands() {
		if strings.Contains(c, "install -m") || strings.Contains(c, "restart") || strings.Contains(c, "cp -p") {
			t.Fatalf("--check changed the machine: %q", c)
		}
	}
}

func TestUpdateLeavesAMachineAloneWhenItIsCurrentNewerOrHasNoSentinel(t *testing.T) {
	cases := []struct {
		name    string
		machine func() *networkMachine
		want    string
	}{
		{"current", func() *networkMachine { return &networkMachine{binary: "0.7.18", sentinel: true} }, "main (sentinel): current at 0.7.18"},
		{"newer", func() *networkMachine { return &networkMachine{binary: "0.7.19", sentinel: true} },
			"main (sentinel): newer than this CLI at 0.7.19: update this CLI before the machine"},
		{"none", func() *networkMachine { return &networkMachine{} }, "main: no sentinel or hub"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := c.machine()
			w := newNetworkWorld(t, m)
			out, err := execute(t, "--config", w.dir, "update", "--skip-cli", "--yes", "--binary", w.binary)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if !strings.Contains(out, c.want) {
				t.Fatalf("want %q:\n%s", c.want, out)
			}
			for _, cmd := range m.commands() {
				if strings.Contains(cmd, "install -m") || strings.Contains(cmd, "restart") {
					t.Fatalf("the machine was changed: %q", cmd)
				}
			}
		})
	}
}

func TestUpdateFromADevelopmentBuildNeedsABinary(t *testing.T) {
	m := &networkMachine{binary: "0.7.17", sentinel: true}
	w := newNetworkWorld(t, m)
	runningVersion(t, "dev")

	out, err := execute(t, "--config", w.dir, "update", "--skip-cli", "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "main (sentinel): no binary to install at 0.7.17: this CLI is a development build, which has no release: give --binary") {
		t.Fatalf("%s", out)
	}
	assertSummary(t, out, "network", "skipped")
}

func TestRollbackPutsThePreviousVersionBackAndProvesIt(t *testing.T) {
	m := &networkMachine{binary: "0.7.18", previous: "0.7.17", hub: true, sentinel: true, hubRuns: "0.7.18", sentRuns: "0.7.18"}
	w := newNetworkWorld(t, m)

	out, err := execute(t, "--config", w.dir, "update", "--rollback", "main")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if m.binary != "0.7.17" || m.hubRuns != "0.7.17" || m.sentRuns != "0.7.17" {
		t.Fatalf("%+v", m)
	}
	if !strings.Contains(out, "main runs 0.7.17 again.") {
		t.Fatalf("%s", out)
	}
}

func TestRollbackWithNothingKeptSaysSo(t *testing.T) {
	m := &networkMachine{binary: "0.7.18", sentinel: true, sentRuns: "0.7.18"}
	w := newNetworkWorld(t, m)

	_, err := execute(t, "--config", w.dir, "update", "--rollback", "main")
	if err == nil || !strings.Contains(err.Error(), "no previous version kept") {
		t.Fatalf("got %v", err)
	}
}

func TestASentinelWithoutAHubThatTrustsThisDeviceIsCheckedAsAService(t *testing.T) {
	m := &networkMachine{binary: "0.7.17", sentinel: true, sentRuns: "0.7.17", staged: "0.7.18"}
	w := newNetworkWorld(t, m)
	if err := os.Remove(filepath.Join(w.dir, hubFileName)); err != nil {
		t.Fatal(err)
	}

	out, err := execute(t, "--config", w.dir, "update", "--skip-cli", "--yes", "--binary", w.binary)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	indexOf(t, m.commands(), "systemctl is-active --quiet devmachine-sentinel")
	assertSummary(t, out, "network", "1 upgraded")
}

func TestDoctorNotesAMachineWhoseSentinelRunsAnEarlierVersion(t *testing.T) {
	m := &networkMachine{binary: "0.7.17", sentinel: true, sentRuns: "0.7.17"}
	w := newNetworkWorld(t, m)

	out, err := execute(t, "--config", w.dir, "doctor")
	if err != nil && !strings.Contains(err.Error(), "some checks failed") {
		t.Fatalf("%v\n%s", err, out)
	}
	line := lineWith(t, out, "network")
	if !strings.HasPrefix(line, "warn") || !strings.Contains(line, "0.7.17 → 0.7.18") || !strings.Contains(line, "`devmachine update` upgrades it") {
		t.Fatalf("not a note with the command: %q", line)
	}
	for _, c := range m.commands() {
		if strings.Contains(c, "install -m") || strings.Contains(c, "restart") {
			t.Fatalf("doctor changed the machine: %q", c)
		}
	}
}
