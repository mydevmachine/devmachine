package commands

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/remote"
)

// pushAnswers plays a machine whose workspaces answer configPushScript: the
// account named in the sudo line says how it can push, if at all.
type pushAnswers struct {
	can    map[string]string
	broken map[string]bool
	ran    []string
}

func (p *pushAnswers) Run(_ context.Context, command string) (string, error) {
	p.ran = append(p.ran, command)
	if command == remote.UnameCommand {
		return "Linux\n", nil
	}
	if strings.Contains(command, "git-receive-pack") {
		for user := range p.broken {
			if strings.Contains(command, "-u '"+user+"'") {
				return "sudo: unknown user " + user, errors.New("exit status 1")
			}
		}
		for user, ways := range p.can {
			if strings.Contains(command, "-u '"+user+"'") {
				return ways, nil
			}
		}
		return "", nil
	}
	return "ID=ubuntu\n", nil
}

func (p *pushAnswers) RunInput(ctx context.Context, command string, _ io.Reader) (string, error) {
	return p.Run(ctx, command)
}

func (p *pushAnswers) Stream(ctx context.Context, command string, stdout, _ io.Writer) error {
	out, err := p.Run(ctx, command)
	_, _ = io.WriteString(stdout, out)
	return err
}

func (p *pushAnswers) Upload(context.Context, string, io.Reader) error { return nil }
func (p *pushAnswers) Close() error                                    { return nil }

func configWithRemote(t *testing.T, remoteURL string) string {
	t.Helper()
	dir := pinnedConfig(t, "v16")
	writeCommandFile(t, dir+"/config.yml", mustRead(t, dir+"/config.yml")+"workspaces:\n  - name: alice\n  - name: bob\n")
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", remoteURL}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func TestDoctorWarnsWhenAWorkspaceCanPushToTheConfiguration(t *testing.T) {
	runningVersion(t, "0.7.18")
	stubLatestCLI(t, "v0.7.18", nil)
	t.Cleanup(stubLatestPackagesRelease(t, "v16"))
	dir := configWithRemote(t, "git@github.com:acme/devmachine-config.git")
	machine := &pushAnswers{can: map[string]string{"alice": "gh\nssh\n"}}
	dialing(t, machine)

	out, _ := execute(t, "--config", dir, "doctor")
	line := lineWith(t, out, CheckConfigWrite)
	if !strings.HasPrefix(line, "warn") || !strings.Contains(line, "alice (gh, ssh) can push to acme/devmachine-config") {
		t.Fatalf("not a warning naming alice: %q", line)
	}
	if strings.Contains(line, "bob") {
		t.Fatalf("bob cannot push: %q", line)
	}
	for _, c := range machine.ran {
		if strings.Contains(c, "git-receive-pack") && !strings.Contains(c, "acme/devmachine-config") {
			t.Fatalf("asked about another repository: %q", c)
		}
	}
}

func TestDoctorPassesWhenNoWorkspaceCanPush(t *testing.T) {
	runningVersion(t, "0.7.18")
	stubLatestCLI(t, "v0.7.18", nil)
	t.Cleanup(stubLatestPackagesRelease(t, "v16"))
	dir := configWithRemote(t, "https://github.com/acme/devmachine-config.git")
	dialing(t, &pushAnswers{})

	out, _ := execute(t, "--config", dir, "doctor")
	line := lineWith(t, out, CheckConfigWrite)
	if !strings.HasPrefix(line, "pass") || !strings.Contains(line, "no workspace can push to acme/devmachine-config") {
		t.Fatalf("%q", line)
	}
}

func TestDoctorSkipsTheWriteCheckForARemoteNotOnGitHub(t *testing.T) {
	runningVersion(t, "0.7.18")
	stubLatestCLI(t, "v0.7.18", nil)
	t.Cleanup(stubLatestPackagesRelease(t, "v16"))
	dir := configWithRemote(t, "git@gitlab.example.com:acme/devmachine-config.git")
	dialing(t, &pushAnswers{})

	out, _ := execute(t, "--config", dir, "doctor")
	if strings.Contains(out, CheckConfigWrite) {
		t.Fatalf("checked a remote it cannot ask:\n%s", out)
	}
}

func TestDoctorWarnsWhenItCouldNotAskAWorkspace(t *testing.T) {
	runningVersion(t, "0.7.18")
	stubLatestCLI(t, "v0.7.18", nil)
	t.Cleanup(stubLatestPackagesRelease(t, "v16"))
	dir := configWithRemote(t, "git@github.com:acme/devmachine-config.git")
	dialing(t, &pushAnswers{broken: map[string]bool{"alice": true, "bob": true}})

	out, _ := execute(t, "--config", dir, "doctor")
	line := lineWith(t, out, CheckConfigWrite)
	if !strings.HasPrefix(line, "warn") || !strings.Contains(line, "could not ask as alice, bob whether it can push") {
		t.Fatalf("passed without asking anyone: %q", line)
	}
}
