package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/packages"
)

func TestAPackageOnTheWrongKindOfTargetIsRefusedAndNothingIsWritten(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"a workspace package on a machine": {
			[]string{"packages", "add", "git-key", "--machine", "main", "--yes"},
			"`devmachine packages add git-key --workspace <name>`",
		},
		"a workspace package on a machine, checked": {
			[]string{"packages", "add", "git-key", "--machine", "main", "--check"},
			"`devmachine packages add git-key --workspace <name>`",
		},
		"a machine package on a workspace": {
			[]string{"packages", "add", "docker", "--workspace", "alice", "--yes"},
			"`devmachine packages add docker --machine <name>`",
		},
		"a machine package on an edited workspace": {
			[]string{"workspaces", "edit", "alice", "--add", "docker", "--yes"},
			"`devmachine packages add docker --machine <name>`",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := configWithKey(t, "workspaces:\n  - name: alice\n    machine: main\n    packages: [workspace]\n")
			writeLocalPackage(t, dir, "workspace", packages.ScopeWorkspace)
			writeLocalPackage(t, dir, "git-key", packages.ScopeWorkspace)
			writeLocalPackage(t, dir, "docker", packages.ScopeMachine)
			path := filepath.Join(dir, "config.yml")
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			_, err = execute(t, append([]string{"--config", dir}, c.args...)...)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want an error with %q", err, c.want)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Fatalf("the refused edit changed the configuration:\n%s", after)
			}
		})
	}
}

func TestPackagesRmCheckSaysRemove(t *testing.T) {
	if got := verbFor(false) + "|" + pastFor(false) + "|" + verbFor(true) + "|" + pastFor(true); got != "remove|removed|add|added" {
		t.Fatalf("got %s", got)
	}
}
