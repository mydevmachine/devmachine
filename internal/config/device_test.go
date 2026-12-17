package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const twoMacs = `machines:
  - name: alice-mac
    self: true
  - name: bob-mac
    hosts: [100.64.0.2]
  - name: server
    hosts: [203.0.113.10]
`

func loadWithDevice(t *testing.T, body string, self *string) (Config, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := DeviceSelf
	t.Cleanup(func() { DeviceSelf = saved })
	DeviceSelf = func() (*string, error) { return self, nil }
	return Load(dir)
}

func TestWithoutADeviceFileTheConfigurationSaysWhichMachineIsSelf(t *testing.T) {
	c, err := loadWithDevice(t, twoMacs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Machines[0].Self || c.Machines[1].Self {
		t.Fatalf("self = %v, %v; want alice-mac only", c.Machines[0].Self, c.Machines[1].Self)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestTheDeviceFileWinsOverTheConfiguration(t *testing.T) {
	bob := "bob-mac"
	c, err := loadWithDevice(t, twoMacs, &bob)
	if err != nil {
		t.Fatal(err)
	}
	alice, me := c.Machines[0], c.Machines[1]
	if alice.Self || !alice.OtherDevice {
		t.Fatalf("alice-mac = self %v, other %v; want somebody else's computer", alice.Self, alice.OtherDevice)
	}
	if !me.Self || !me.SelfByDevice {
		t.Fatalf("bob-mac = self %v, by device %v; want this computer", me.Self, me.SelfByDevice)
	}
	if me.User != DefaultAdminUser || me.Port != DefaultPort {
		t.Fatalf("bob-mac keeps its address defaults for the others: user %q port %d", me.User, me.Port)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate() = %v; a device's self keeps its hosts and another device's self needs none", err)
	}
}

func TestADeviceThatIsNoMachineLeavesNoSelf(t *testing.T) {
	none := ""
	c, err := loadWithDevice(t, twoMacs, &none)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range c.Machines {
		if m.Self {
			t.Fatalf("%s is self; want none", m.Name)
		}
	}
	if !c.Machines[0].OtherDevice {
		t.Fatal("alice-mac should be another device's computer")
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestTheDeviceSelfIsNeverWrittenToTheConfiguration(t *testing.T) {
	bob := "bob-mac"
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(twoMacs), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := DeviceSelf
	t.Cleanup(func() { DeviceSelf = saved })
	DeviceSelf = func() (*string, error) { return &bob, nil }
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.Machines[1].Packages = []string{"base"}
	if err := Save(dir, c); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(body), "self: true") != 1 || !strings.Contains(string(body), "name: alice-mac\n    self: true") {
		t.Fatalf("the file changed who is self:\n%s", body)
	}
}
