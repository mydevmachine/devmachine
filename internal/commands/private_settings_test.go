package commands

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/packages"
)

const settingsWholeConfig = `domain: example.com
machines:
  - name: main
    hosts: [203.0.113.10]
    packages: [base, gate]
    settings:
      gate.from: 100.64.0.7
      gate.port: 7433
  - name: office
    hosts: [203.0.113.11]
workspaces:
  - name: alice
    machine: main
    packages: [workspace]
`

// gatePackage is a local package whose `from` setting is an address.
func gatePackage(t *testing.T, dir string) {
	t.Helper()
	writeLocalPackage(t, dir, "gate", packages.ScopeMachine)
	path := filepath.Join(packages.LocalDir(dir), "gate", "package.yml")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body = append(body, []byte("variables:\n  from:\n    summary: Who may call.\n    default: \"\"\n    private: true\n  port:\n    summary: The port.\n    default: 7433\n")...)
	writeText(t, path, string(body))
}

func settingOf(t *testing.T, dir, machine, key string) any {
	t.Helper()
	c, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.Machine(machine)
	if err != nil {
		t.Fatal(err)
	}
	return m.Settings[key]
}

func TestASplitTakesTheSettingsAPackageCallsPrivate(t *testing.T) {
	n := newLayerNet(t, "main-hub", "office-hub")
	a := n.device("laptop", settingsWholeConfig)
	gatePackage(t, a.dir)
	n.git(a, n.hubs[0].dir, n.hubs[1].dir)

	plan := a.must(t, "config", "split")
	if !strings.Contains(plan, "gate.from") || strings.Contains(plan, "gate.port") {
		t.Fatalf("plan:\n%s", plan)
	}
	a.must(t, "config", "split", "--yes")
	n.git(a, n.hubs[0].dir, n.hubs[1].dir)
	shared, _ := os.ReadFile(filepath.Join(a.dir, config.FileName))
	if strings.Contains(string(shared), "100.64.0.7") || !strings.Contains(string(shared), "gate.port") {
		t.Fatalf("config.yml:\n%s", shared)
	}
	for _, h := range n.hubs {
		activatePrivate(h.dir, h.store, &h.log)
		if got := settingOf(t, h.dir, "main", "gate.from"); got != "100.64.0.7" {
			t.Fatalf("%s reads gate.from as %v\n%s", h.name, got, h.log.String())
		}
	}
}

func TestASettingMadePrivateAfterTheSplitMovesAndAnEditKeepsItThere(t *testing.T) {
	n, a, b := splitNet(t)
	gatePackage(t, a.dir)
	a.must(t, "packages", "add", "gate", "--machine", "main", "--yes")
	a.must(t, "machines", "edit", "main", "--set", "gate.from=100.64.0.9", "--yes")
	shared, _ := os.ReadFile(filepath.Join(a.dir, config.FileName))
	if strings.Contains(string(shared), "100.64.0.9") {
		t.Fatalf("an edit put a private setting in config.yml:\n%s", shared)
	}
	n.git(a, n.hubs[0].dir, n.hubs[1].dir, b.dir)
	if out := b.must(t, "config", "sync"); !strings.Contains(out, "Taken from the hubs") {
		t.Fatal(out)
	}
	if got := settingOf(t, b.dir, "main", "gate.from"); got != "100.64.0.9" {
		t.Fatalf("desktop reads gate.from as %v", got)
	}
	if out, err := a.run(t, "config", "split"); err == nil || !strings.Contains(err.Error(), "already split") {
		t.Fatalf("nothing left to move: %v\n%s", err, out)
	}
}

func TestAPrivateSettingWaitsForHubsThatCanHoldIt(t *testing.T) {
	n, a, _ := splitNet(t)
	gatePackage(t, a.dir)
	a.must(t, "packages", "add", "gate", "--machine", "main", "--yes")
	n.hubs[1].oldSettings = true
	if _, err := a.run(t, "machines", "edit", "main", "--set", "gate.from=100.64.0.9", "--yes"); err == nil || !strings.Contains(err.Error(), "office-hub: is too old to hold package settings") {
		t.Fatalf("got %v", err)
	}
	if settingOf(t, a.dir, "main", "gate.from") != nil {
		t.Fatal("a refused edit wrote the setting")
	}
}

func TestAnEditStopsWhenItCannotTellWhetherASettingIsPrivate(t *testing.T) {
	_, a, _ := splitNet(t)
	gatePackage(t, a.dir)
	a.must(t, "packages", "add", "gate", "--machine", "main", "--yes")
	if err := os.RemoveAll(filepath.Join(packages.LocalDir(a.dir), "gate")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.run(t, "machines", "edit", "main", "--set", "gate.from=100.64.0.9", "--yes"); err == nil || !strings.Contains(err.Error(), "cannot tell whether the settings of gate are private") {
		t.Fatalf("got %v", err)
	}
}

func TestDoctorNamesAPrivateSettingLeftInConfigYml(t *testing.T) {
	_, a, _ := splitNet(t)
	writeLocalPackage(t, a.dir, "gate", packages.ScopeMachine)
	a.must(t, "packages", "add", "gate", "--machine", "main", "--yes")
	if err := config.SetMachineSettings(a.dir, "main", map[string]any{"gate.from": "100.64.0.9"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := privateSettingsCheck(&options{configDir: a.dir, machine: "main"}, a.dir); ok {
		t.Fatal("warned about a setting nobody calls private")
	}
	// The package learns to call it private only now, as after a packages pin.
	path := filepath.Join(packages.LocalDir(a.dir), "gate", "package.yml")
	body, _ := os.ReadFile(path)
	writeText(t, path, string(body)+"variables:\n  from:\n    summary: Who may call.\n    default: \"\"\n    private: true\n")
	opts := &options{configDir: a.dir, machine: "main"}
	c, ok := privateSettingsCheck(opts, a.dir)
	if !ok || !strings.Contains(c.Detail, "gate.from") || !strings.Contains(c.Detail, "config split --yes") {
		t.Fatalf("got %+v %v", c, ok)
	}
	a.must(t, "config", "split", "--yes")
	if _, ok := privateSettingsCheck(opts, a.dir); ok {
		t.Fatal("still warned after the split moved it")
	}
}

func TestAReleasePinnedAMomentAgoIsFetchedToTellWhetherASettingIsPrivate(t *testing.T) {
	dir, release := t.TempDir(), t.TempDir()
	gatePackage(t, release)
	fetched := false
	t.Cleanup(swap(&openStore, func(_ context.Context, _, _ string) (*packages.Store, error) {
		fetched = true
		return packages.OpenCached(release, ""), nil
	}))
	keys, unknown := privateSettingKeysOrUnknown(context.Background(), dir, "v99", map[string]any{"gate.from": "100.64.0.9"})
	if !fetched || len(unknown) != 0 || len(keys) != 1 || keys[0] != "gate.from" {
		t.Fatalf("fetched %v, keys %v, unknown %v", fetched, keys, unknown)
	}
}
