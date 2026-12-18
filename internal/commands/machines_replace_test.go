package commands

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/facts"
	"github.com/mydevmachine/devmachine/internal/hostkeys"
)

const rebuiltMachine = `machines:
  - name: main
    hosts: [tailscale:main, 203.0.113.10]
    packages: [base, docker]
    settings:
      base.timezone: UTC
workspaces:
  - name: alice
    machine: main
`

func TestMachinesReplaceKeepsEverythingButTheAddressAndHostKey(t *testing.T) {
	dir := writeConfigDir(t, rebuiltMachine)
	steps := stubBootstrap(t, bootstrapStubs{keyWorks: false})

	out, err := executeWithInput(t, "root password\n", "--config", dir, "machines", "replace", "main",
		"--address", "198.51.100.40", "--fingerprint", hostkeys.Fingerprint(steps.hostKey), "--password-stdin")
	if err != nil {
		t.Fatalf("replace returned %v (%s)", err, out)
	}
	if steps.password != "root password" || !steps.installedKey || !steps.proved || !steps.hardened {
		t.Fatalf("it did not take the new server over: %q", steps.events)
	}

	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, err := cfg.Machine("main")
	if err != nil {
		t.Fatal(err)
	}
	var hosts []string
	for _, h := range m.Hosts {
		hosts = append(hosts, h.Address)
	}
	if !slices.Equal(hosts, []string{"tailscale:main", "198.51.100.40"}) {
		t.Fatalf("hosts = %v, want the private entry kept and the new address in place of the old", hosts)
	}
	if !slices.Equal(m.Packages, []string{"base", "docker"}) || m.Settings["base.timezone"] != "UTC" {
		t.Fatalf("packages or settings changed: %v %v", m.Packages, m.Settings)
	}
	if len(cfg.WorkspacesOn("main")) != 1 {
		t.Fatal("the workspace lost its machine")
	}
	store, err := hostkeys.Open(filepath.Join(dir, config.KnownHostsFileName))
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.Key("main", 22)
	if err != nil || hostkeys.Fingerprint(key) != hostkeys.Fingerprint(steps.hostKey) {
		t.Fatalf("the new host key was not trusted: %v", err)
	}
	if !strings.Contains(out, "devmachine sync --machine main") {
		t.Fatalf("it does not say what to run next:\n%s", out)
	}
}

func TestMachinesReplaceChangesNothingWhenTheNewServerIsNotTakenOver(t *testing.T) {
	dir := writeConfigDir(t, rebuiltMachine)
	before := readConfigFile(t, dir)
	steps := stubBootstrap(t, bootstrapStubs{keyWorks: false})

	if _, err := executeWithInput(t, "", "--config", dir, "machines", "replace", "main",
		"--address", "198.51.100.40", "--fingerprint", hostkeys.Fingerprint(steps.hostKey)); err == nil {
		t.Fatal("a key that does not log in, and no password, was accepted")
	}
	if after := readConfigFile(t, dir); after != before {
		t.Fatalf("a failed replace changed config.yml:\n%s", after)
	}
	if _, err := os.Stat(filepath.Join(dir, config.KnownHostsFileName)); !os.IsNotExist(err) {
		t.Fatal("a failed replace trusted the new host key")
	}
}

func TestMachinesReplaceRefusesAPrivateNetworkEntryAsTheAddress(t *testing.T) {
	dir := writeConfigDir(t, rebuiltMachine)
	_, err := executeWithInput(t, "", "--config", dir, "machines", "replace", "main", "--address", "tailscale:main")
	if err == nil || !strings.Contains(err.Error(), "public IP") {
		t.Fatalf("err = %v", err)
	}
}

func TestReplacedHostsPutsTheNewAddressWhereTheFirstLiteralWas(t *testing.T) {
	for _, tt := range []struct {
		old  []string
		want []string
	}{
		{[]string{"203.0.113.10"}, []string{"198.51.100.40"}},
		{[]string{"203.0.113.10", "tailscale:main", "main.local"}, []string{"198.51.100.40", "tailscale:main"}},
		{[]string{"tailscale:main"}, []string{"tailscale:main", "198.51.100.40"}},
	} {
		var old []config.Host
		for _, a := range tt.old {
			old = append(old, config.Host{Address: a})
		}
		if got := replacedHosts(old, "198.51.100.40"); !slices.Equal(got, tt.want) {
			t.Errorf("replacedHosts(%v) = %v, want %v", tt.old, got, tt.want)
		}
	}
}

func TestMachinesReplaceKeepsTheOldFactsWhenItFails(t *testing.T) {
	dir := writeConfigDir(t, rebuiltMachine)
	old := facts.Facts{System: "Linux", Distribution: "Ubuntu"}
	if _, err := facts.Save(dir, "main", old); err != nil {
		t.Fatal(err)
	}
	steps := stubBootstrap(t, bootstrapStubs{keyWorks: false})

	if _, err := executeWithInput(t, "", "--config", dir, "machines", "replace", "main",
		"--address", "198.51.100.40", "--fingerprint", hostkeys.Fingerprint(steps.hostKey)); err == nil {
		t.Fatal("a key that does not log in, and no password, was accepted")
	}
	got, found, err := facts.Load(dir, "main")
	if err != nil || !found || got.Distribution != "Ubuntu" {
		t.Fatalf("facts = %+v, %v, %v; want the old server's kept", got, found, err)
	}
}
