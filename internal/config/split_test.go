package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const wholeConfig = `# my network
domain: example.com
packages: v64
machines:
  - name: main
    hosts: [203.0.113.10]
    user: admin
    port: 2222
    packages: [base, docker] # the server
workspaces:
  - name: web
    machine: main
    user: webuser
    packages: [dev]
    routes:
      - host: app.example.com
        port: 3000
`

func splitDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(wholeConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Split(dir); err != nil {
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

func yamlOf(t *testing.T, c Config) string {
	t.Helper()
	body, err := yaml.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestASplitConfigYmlRevealsNoAddressLoginOrDomain(t *testing.T) {
	dir := splitDir(t)
	shared := read(t, dir, FileName)
	for _, secret := range []string{"203.0.113.10", "admin", "2222", "example.com", "webuser", "3000", "machine: main"} {
		if strings.Contains(shared, secret) {
			t.Fatalf("config.yml still holds %q:\n%s", secret, shared)
		}
	}
	for _, kept := range []string{"# my network", "packages: [base, docker] # the server", "v64", "- name: web"} {
		if !strings.Contains(shared, kept) {
			t.Fatalf("config.yml lost %q:\n%s", kept, shared)
		}
	}
	if leaked, _ := PrivateFields([]byte(shared)); len(leaked) != 0 {
		t.Fatalf("private fields left: %v", leaked)
	}
	private := read(t, dir, PrivateFileName)
	for _, want := range []string{"203.0.113.10", "example.com", "app.example.com", "webuser"} {
		if !strings.Contains(private, want) {
			t.Fatalf("%s lacks %q:\n%s", PrivateFileName, want, private)
		}
	}
	if info, _ := os.Stat(filepath.Join(dir, PrivateFileName)); info.Mode().Perm() != 0o600 {
		t.Fatalf("%s is %v", PrivateFileName, info.Mode().Perm())
	}
}

func TestAReleaseBeforeTheSplitStopsAtTheGuardInsteadOfActingOnHalf(t *testing.T) {
	dir := splitDir(t)
	var old Config
	if err := yaml.Unmarshal([]byte(read(t, dir, FileName)), &old); err != nil {
		t.Fatal(err)
	}
	err := old.Validate()
	if err == nil || !strings.Contains(err.Error(), GuardMachine) {
		t.Fatalf("an older reader of the split config.yml got %v", err)
	}
}

func TestEveryWriterKeepsThePrivateLayerPrivate(t *testing.T) {
	dir := splitDir(t)
	if err := SetMachineHosts(dir, "main", []string{"198.51.100.7"}); err != nil {
		t.Fatal(err)
	}
	if err := AddRoute(dir, "web", Route{Host: "api.example.com", Port: 4000}); err != nil {
		t.Fatal(err)
	}
	if err := AddMachine(dir, Machine{Name: "lab", Hosts: []Host{{Address: "192.0.2.5"}}}); err != nil {
		t.Fatal(err)
	}
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := c.Machine("main")
	w, _ := c.Workspace("web")
	if m.Hosts[0].Address != "198.51.100.7" || len(w.Routes) != 2 || w.Machine != "main" {
		t.Fatalf("main %+v, web %+v", m, w)
	}
	if lab, err := c.Machine("lab"); err != nil || lab.Hosts[0].Address != "192.0.2.5" {
		t.Fatalf("lab %+v %v", lab, err)
	}
	shared := read(t, dir, FileName)
	if leaked, _ := PrivateFields([]byte(shared)); len(leaked) != 0 || strings.Contains(shared, "198.51.100.7") {
		t.Fatalf("a writer put private fields in config.yml: %v\n%s", leaked, shared)
	}
	if strings.Count(shared, GuardMachine) != 1 {
		t.Fatalf("the guard is not there once:\n%s", shared)
	}
	if err := RemoveMachine(dir, "lab"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(read(t, dir, PrivateFileName), "192.0.2.5") {
		t.Fatal("a removed machine's address stayed in the private layer")
	}
}

func TestASplitConfigurationWithoutItsPrivateLayerSaysSo(t *testing.T) {
	dir := splitDir(t)
	if err := os.Remove(filepath.Join(dir, PrivateFileName)); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), PrivateFileName) {
		t.Fatalf("got %v", err)
	}
}

func TestJoinPutsEverythingBack(t *testing.T) {
	dir := splitDir(t)
	if err := Join(dir); err != nil {
		t.Fatal(err)
	}
	if IsSplit(dir) {
		t.Fatal("private.yml is still there")
	}
	whole := read(t, dir, FileName)
	if strings.Contains(whole, GuardMachine) || !strings.Contains(whole, "203.0.113.10") || !strings.Contains(whole, "# my network") {
		t.Fatalf("joined:\n%s", whole)
	}
	if _, err := Load(dir); err != nil {
		t.Fatal(err)
	}
}

func TestAHandEditThatWouldLoseOrHidePrivateDataIsRefused(t *testing.T) {
	dir := splitDir(t)
	shared := read(t, dir, FileName)
	renamed := strings.Replace(shared, "- name: main", "- name: server", 1)
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(renamed), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), `"main"`) {
		t.Fatalf("a rename by hand dropped main's address: %v", err)
	}
	pasted := strings.Replace(shared, "- name: main\n", "- name: main\n    hosts: [192.0.2.99]\n", 1)
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(pasted), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "machines.main.hosts") {
		t.Fatalf("hosts pasted into config.yml were read over in silence: %v", err)
	}
}

func TestCommentsOnMovedFieldsTravelWithThem(t *testing.T) {
	dir := t.TempDir()
	body := "machines:\n  - name: main\n    # the office line\n    hosts: [203.0.113.10] # static\n"
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Split(dir); err != nil {
		t.Fatal(err)
	}
	private := read(t, dir, PrivateFileName)
	if !strings.Contains(private, "# the office line") || !strings.Contains(private, "# static") {
		t.Fatalf("comments lost:\n%s", private)
	}
	if err := Join(dir); err != nil {
		t.Fatal(err)
	}
	if whole := read(t, dir, FileName); !strings.Contains(whole, "# the office line") {
		t.Fatalf("comments lost on join:\n%s", whole)
	}
}

func TestAJoinThatStoppedHalfwayFinishesWhenRunAgain(t *testing.T) {
	dir := splitDir(t)
	document, err := readDocument(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeYAML(filepath.Join(dir, FileName), document, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("a config.yml and a private.yml both holding the fields loaded")
	}
	if err := Join(dir); err != nil || IsSplit(dir) {
		t.Fatalf("rerun join: %v, split %v", err, IsSplit(dir))
	}
	if _, err := Load(dir); err != nil {
		t.Fatal(err)
	}
}

func TestSplitAddsPrivateYmlToAnOlderGitignore(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("keys/"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(wholeConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Split(dir); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir, ".gitignore"); got != "keys/\nprivate.yml\n" {
		t.Fatalf(".gitignore: %q", got)
	}
}
