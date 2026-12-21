package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const settingsConfig = `packages: v64
machines:
  - name: main
    hosts: [203.0.113.10]
    packages: [base, gate]
    settings:
      gate.from: 100.64.0.7 # the phone
      base.hostname: main
workspaces:
  - name: web
    machine: main
    packages: [gate]
    settings:
      gate.from: 100.64.0.8
`

func settingsSplit(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(settingsConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Split(dir, "gate.from"); err != nil {
		t.Fatal(err)
	}
	after, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if yamlOf(t, before) != yamlOf(t, after) {
		t.Fatalf("the split changed the configuration:\n%s\n---\n%s", yamlOf(t, before), yamlOf(t, after))
	}
	return dir
}

func TestASplitMovesThePrivateSettingsAndKeepsTheRest(t *testing.T) {
	dir := settingsSplit(t)
	shared, private := read(t, dir, FileName), read(t, dir, PrivateFileName)
	if strings.Contains(shared, "100.64.0.") || !strings.Contains(shared, "base.hostname: main") {
		t.Fatalf("config.yml:\n%s", shared)
	}
	for _, want := range []string{"format: 2", PrivateSettingsKey, "gate.from: 100.64.0.7", "# the phone", "gate.from: 100.64.0.8"} {
		if !strings.Contains(private, want) {
			t.Fatalf("private.yml lacks %q:\n%s", want, private)
		}
	}
}

func TestAPrivateSettingStaysPrivateWhenItChanges(t *testing.T) {
	dir := settingsSplit(t)
	if err := SetMachineSettings(dir, "main", map[string]any{"gate.from": "100.64.0.9", "base.hostname": "main"}); err != nil {
		t.Fatal(err)
	}
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := c.Machine("main")
	if m.Settings["gate.from"] != "100.64.0.9" {
		t.Fatalf("main's settings: %v", m.Settings)
	}
	if shared := read(t, dir, FileName); strings.Contains(shared, "100.64.0.9") {
		t.Fatalf("the new value went to config.yml:\n%s", shared)
	}
	if leaked, _ := LeakedSettings(dir, []byte(read(t, dir, FileName))); len(leaked) != 0 {
		t.Fatalf("leaked %v", leaked)
	}
}

func TestASettingAddedToThePrivateLayerLaterMovesThere(t *testing.T) {
	dir := splitDir(t)
	if err := SetMachineSettings(dir, "main", map[string]any{"docker.mirror": "192.0.2.4"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, dir, FileName), "192.0.2.4") {
		t.Fatal("a setting nobody called private left config.yml")
	}
	if strings.Contains(read(t, dir, PrivateFileName), "format: 2") {
		t.Fatal("private.yml moved to format 2 with no setting in it")
	}
	if err := AddPrivateSettings(dir, "docker.mirror"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(read(t, dir, FileName), "192.0.2.4") || !strings.Contains(read(t, dir, PrivateFileName), "docker.mirror: 192.0.2.4") {
		t.Fatalf("config.yml:\n%s\nprivate.yml:\n%s", read(t, dir, FileName), read(t, dir, PrivateFileName))
	}
	if keys, _ := PrivateSettings(dir); len(keys) != 1 || keys[0] != "docker.mirror" {
		t.Fatalf("keys %v", keys)
	}
}

func TestAPrivateSettingPastedIntoConfigYmlIsRefused(t *testing.T) {
	dir := settingsSplit(t)
	shared := read(t, dir, FileName)
	pasted := strings.Replace(shared, "base.hostname: main", "base.hostname: main\n      gate.from: 192.0.2.99", 1)
	if pasted == shared {
		t.Fatalf("the test did not paste anything:\n%s", shared)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(pasted), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "machines.main.settings.gate.from") {
		t.Fatalf("a private setting pasted into config.yml was read: %v", err)
	}
	if leaked, _ := LeakedSettings(dir, []byte(pasted)); len(leaked) != 1 {
		t.Fatalf("the commit guard would let it through: %v", leaked)
	}
}

func TestJoinPutsThePrivateSettingsBack(t *testing.T) {
	dir := settingsSplit(t)
	if err := Join(dir); err != nil {
		t.Fatal(err)
	}
	whole := read(t, dir, FileName)
	if !strings.Contains(whole, "gate.from: 100.64.0.7") || !strings.Contains(whole, "gate.from: 100.64.0.8") || strings.Contains(whole, PrivateSettingsKey) {
		t.Fatalf("joined:\n%s", whole)
	}
	if _, err := Load(dir); err != nil {
		t.Fatal(err)
	}
}

func TestAPrivateLayerOfAnUnknownFormatIsRefused(t *testing.T) {
	dir := settingsSplit(t)
	private := strings.Replace(read(t, dir, PrivateFileName), "format: 2", "format: 3", 1)
	if err := os.WriteFile(filepath.Join(dir, PrivateFileName), []byte(private), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "update the CLI") {
		t.Fatalf("got %v", err)
	}
}

func TestASettingInBothFilesIsRefused(t *testing.T) {
	dir := settingsSplit(t)
	shared := read(t, dir, FileName)
	both := strings.Replace(shared, "base.hostname: main", "base.hostname: main\n      gate.port: 1", 1)
	private := strings.Replace(read(t, dir, PrivateFileName), "gate.from: 100.64.0.7", "gate.from: 100.64.0.7\n      gate.port: 2", 1)
	if both == shared || private == read(t, dir, PrivateFileName) {
		t.Fatal("the test did not edit anything")
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(both), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, PrivateFileName), []byte(private), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "both set gate.port") {
		t.Fatalf("got %v", err)
	}
}

func TestRemovingAWorkspaceTakesItsPrivateSettings(t *testing.T) {
	dir := settingsSplit(t)
	if err := RemoveWorkspace(dir, "web"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(read(t, dir, PrivateFileName), "100.64.0.8") {
		t.Fatalf("a removed workspace's setting stayed:\n%s", read(t, dir, PrivateFileName))
	}
	if !strings.Contains(read(t, dir, PrivateFileName), "100.64.0.7") {
		t.Fatal("the machine's setting went with it")
	}
}

func TestAnInterruptedJoinOfSettingsFinishes(t *testing.T) {
	dir := settingsSplit(t)
	document, err := readDocument(dir)
	if err != nil {
		t.Fatal(err)
	}
	// What a join that stopped before removing private.yml leaves.
	if err := writeYAML(filepath.Join(dir, FileName), document, 0o600); err != nil {
		t.Fatal(err)
	}
	if joined, err := joinedAlready(dir); err != nil || !joined {
		t.Fatalf("a config.yml with the settings back reads as not joined: %v", err)
	}
	if err := Join(dir); err != nil {
		t.Fatal(err)
	}
	if IsSplit(dir) || !strings.Contains(read(t, dir, FileName), "100.64.0.8") {
		t.Fatal("the join did not finish")
	}
}

func TestTheHubsAddressesAreKeptAcrossWritesAndNeverDropped(t *testing.T) {
	dir := settingsSplit(t)
	if err := SetPrivateHubs(dir, map[string]string{"a-hub": "http://100.64.0.1:7533", "b-hub": "http://100.64.0.2:7533"}); err != nil {
		t.Fatal(err)
	}
	if err := SetMachineSettings(dir, "main", map[string]any{"gate.from": "100.64.0.9"}); err != nil {
		t.Fatal(err)
	}
	// A retry after a refused push writes a list without b-hub.
	if err := SetPrivateHubs(dir, map[string]string{"a-hub": "http://100.64.0.3:7533"}); err != nil {
		t.Fatal(err)
	}
	hubs, err := PrivateHubs(dir)
	if err != nil || hubs["a-hub"] != "http://100.64.0.3:7533" || hubs["b-hub"] != "http://100.64.0.2:7533" {
		t.Fatalf("hubs %v %v", hubs, err)
	}
	if strings.Contains(read(t, dir, FileName), "100.64.0.") {
		t.Fatal("a hub's address reached config.yml")
	}
	if err := DropPrivateHubs(dir); err != nil {
		t.Fatal(err)
	}
	if hubs, _ := PrivateHubs(dir); len(hubs) != 0 {
		t.Fatalf("still %v", hubs)
	}
}
