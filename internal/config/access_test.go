package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAMachineWithoutAccessIsAdministered(t *testing.T) {
	dir := configDirWith(t, "machines:\n  - name: main\n    hosts: [203.0.113.10]\n")

	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := cfg.Machine("main")
	if m.AccountOnly() || m.AccessLabel() != "administrator" {
		t.Fatalf("a machine that says nothing is %q, account only %v", m.AccessLabel(), m.AccountOnly())
	}
}

func TestALevelThisCLIDoesNotKnowCountsAsAccountOnly(t *testing.T) {
	for access, want := range map[string]bool{
		"":                  false,
		AccessAdministrator: false,
		AccessAccount:       true,
		"tenant":            true,
	} {
		if got := (Machine{Access: access}).AccountOnly(); got != want {
			t.Errorf("access %q: account only = %v, want %v", access, got, want)
		}
	}
}

func TestSetMachineAccessLowersAndRaisesWithTheLogin(t *testing.T) {
	dir := configDirWith(t, "machines:\n  - name: main  # the server\n    hosts: [203.0.113.10]\n  - name: other\n    hosts: [203.0.113.20]\n")

	if err := SetMachineAccess(dir, "main", AccessAccount, "alice"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := cfg.Machine("main")
	if !m.AccountOnly() || m.User != "alice" {
		t.Fatalf("after lowering: access %q, user %q", m.Access, m.User)
	}
	if o, _ := cfg.Machine("other"); o.AccountOnly() {
		t.Fatal("it lowered another machine")
	}

	if err := SetMachineAccess(dir, "main", AccessAdministrator, "root"); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "access") {
		t.Fatalf("administrator is what no `access` already means, so the key should go:\n%s", body)
	}
	if !strings.Contains(string(body), "the server") {
		t.Fatalf("the comment is gone:\n%s", body)
	}
	cfg, _ = Load(dir)
	if m, _ := cfg.Machine("main"); m.AccountOnly() || m.User != "root" {
		t.Fatalf("after raising: access %q, user %q", m.Access, m.User)
	}
}

func TestSetMachineAccessRefusesAnUnknownLevelOrMachine(t *testing.T) {
	dir := configDirWith(t, "machines:\n  - name: main\n    hosts: [203.0.113.10]\n")

	if err := SetMachineAccess(dir, "main", "tenant", "alice"); err == nil {
		t.Fatal("it wrote a level it does not know")
	}
	if err := SetMachineAccess(dir, "sandbox", AccessAccount, "alice"); err == nil {
		t.Fatal("it edited a machine that is not there")
	}
	if err := SetMachineAccess(dir, "main", AccessAccount, ""); err == nil {
		t.Fatal("it wrote an account-only machine with no account")
	}
}

func TestOnASplitConfigTheAccountStaysPrivateAndTheLevelDoesNot(t *testing.T) {
	dir := splitDir(t)

	if err := SetMachineAccess(dir, "main", AccessAccount, "alice"); err != nil {
		t.Fatal(err)
	}
	public, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), "alice") || !strings.Contains(string(public), "access: account") {
		t.Fatalf("config.yml should hold the level and not the account:\n%s", public)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := cfg.Machine("main"); !m.AccountOnly() || m.User != "alice" {
		t.Fatalf("access %q, user %q", m.Access, m.User)
	}
}

func TestAddMachineWritesAnAccountOnlyLevel(t *testing.T) {
	dir := configDirWith(t, "machines:\n  - name: main\n    hosts: [203.0.113.10]\n")

	m := Machine{Name: "client", Hosts: []Host{{Address: "203.0.113.30"}}, User: "alice", Access: AccessAccount}
	if err := AddMachine(dir, m); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := cfg.Machine("client"); !got.AccountOnly() || got.User != "alice" {
		t.Fatalf("access %q, user %q", got.Access, got.User)
	}
}

func TestValidateRefusesAnAccessLevelOnASelfMachine(t *testing.T) {
	cfg := Config{Machines: []Machine{{Name: "mac", Self: true, Access: AccessAccount}}}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "access") {
		t.Fatalf("err = %v", err)
	}
}

func TestAKeyPathFromAnotherComputerResolvesToThisConfigurationsOwnKey(t *testing.T) {
	dir := configDirWith(t, "machines:\n  - name: main\n    hosts: [203.0.113.10]\n    key: /home/someone-else/.config/devmachine/keys/main\n")
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := cfg.Machine("main"); m.KeyPath() != "/home/someone-else/.config/devmachine/keys/main" {
		t.Fatalf("with no local key, the path stays as written: %q", m.KeyPath())
	}

	local := filepath.Join(dir, "keys", "main")
	if err := os.MkdirAll(filepath.Dir(local), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _ = Load(dir)
	m, _ := cfg.Machine("main")
	if m.KeyPath() != local || m.Key != "/home/someone-else/.config/devmachine/keys/main" {
		t.Fatalf("key %q resolves to %q, want this configuration's own", m.Key, m.KeyPath())
	}

	elsewhere := filepath.Join(t.TempDir(), "main")
	if err := os.WriteFile(elsewhere, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir2 := configDirWith(t, "machines:\n  - name: main\n    hosts: [203.0.113.10]\n    key: "+elsewhere+"\n")
	cfg, _ = Load(dir2)
	if m, _ := cfg.Machine("main"); m.KeyPath() != elsewhere {
		t.Fatalf("a path that exists is taken as written: %q", m.KeyPath())
	}
}
