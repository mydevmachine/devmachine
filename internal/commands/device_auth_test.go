package commands

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/device"
)

const twoMacsConfig = `machines:
  - name: alice-mac
    self: true
  - name: bob-mac
    hosts: [100.64.0.2]
`

func freshState(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(device.EnvVar, dir)
	return dir
}

func TestDeviceSelfWinsOverTheConfiguration(t *testing.T) {
	freshState(t)
	dir := writeConfigDir(t, twoMacsConfig)
	out, err := execute(t, "--config", dir, "--format", "json", "device", "show")
	if err != nil {
		t.Fatal(err)
	}
	var before deviceInfo
	if err := json.Unmarshal([]byte(out), &before); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if before.Self != "alice-mac" || before.SelfFrom != "config.yml" {
		t.Fatalf("before: %+v", before)
	}
	if _, err := execute(t, "--config", dir, "device", "self", "bob-mac"); err != nil {
		t.Fatal(err)
	}
	out, _ = execute(t, "--config", dir, "--format", "json", "device", "show")
	var after deviceInfo
	if err := json.Unmarshal([]byte(out), &after); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if after.Self != "bob-mac" || after.SelfFrom != "device file" {
		t.Fatalf("after: %+v", after)
	}
	if !strings.HasPrefix(after.PublicKey, "ssh-ed25519 ") || after.Fingerprint != before.Fingerprint {
		t.Fatalf("the key changed or is missing: %+v", after)
	}
}

func TestDeviceSelfRefusesAMachineNotConfigured(t *testing.T) {
	freshState(t)
	dir := writeConfigDir(t, twoMacsConfig)
	if _, err := execute(t, "--config", dir, "device", "self", "carol-mac"); err == nil {
		t.Fatal("an unknown machine was accepted")
	}
	if _, err := execute(t, "--config", dir, "device", "self"); err == nil {
		t.Fatal("neither a machine nor --none was accepted")
	}
}

func TestAuthJoinTrustsThisDeviceOnce(t *testing.T) {
	freshState(t)
	dir := writeConfigDir(t, twoMacsConfig)
	if _, err := execute(t, "--config", dir, "device", "name", "alice-mac"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, "--config", dir, "auth", "join"); err != nil {
		t.Fatal(err)
	}
	f, err := auth.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	d, ok := f.Named("alice-mac")
	if !ok || d.Role != auth.Principal {
		t.Fatalf("auth.yml = %+v", f)
	}
	if _, err := execute(t, "--config", dir, "auth", "join"); err == nil {
		t.Fatal("joining twice was accepted")
	}
}

func TestAuthAddListAndRemove(t *testing.T) {
	freshState(t)
	dir := writeConfigDir(t, twoMacsConfig)
	other := t.TempDir()
	key, err := device.PublicKey(other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, "--config", dir, "auth", "add", "server", "--role", "sentinel", "--key", key); err != nil {
		t.Fatal(err)
	}
	out, err := execute(t, "--config", dir, "auth", "list")
	if err != nil || !strings.Contains(out, "server") || !strings.Contains(out, "sentinel") {
		t.Fatalf("list = %q, %v", out, err)
	}
	if _, err := execute(t, "--config", dir, "auth", "rm", "server"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, "--config", dir, "auth", "rm", "server"); err == nil {
		t.Fatal("removing a device twice was accepted")
	}
}
