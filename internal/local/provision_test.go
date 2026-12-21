package local

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func provisionScript(t *testing.T, d Distro, root string) string {
	t.Helper()
	var template struct {
		Provision []struct {
			Script string `yaml:"script"`
		} `yaml:"provision"`
	}
	if err := yaml.Unmarshal(Template(d), &template); err != nil {
		t.Fatal(err)
	}
	if len(template.Provision) != 1 {
		t.Fatalf("got %d provision scripts, want 1", len(template.Provision))
	}
	return strings.NewReplacer(
		"/var/lib/", root+"/var/lib/",
		"/etc/ssh/", root+"/etc/ssh/",
		"/root/.ssh/", root+"/root/.ssh/",
	).Replace(template.Provision[0].Script)
}

func TestARestartKeepsTheKeyAndTheLoginSettingsSetupLeft(t *testing.T) {
	for _, d := range []Distro{Ubuntu, Arch} {
		t.Run(string(d), func(t *testing.T) {
			root := t.TempDir()
			for _, dir := range []string{"var/lib", "etc/ssh/sshd_config.d", "root/.ssh", "bin"} {
				if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"chpasswd", "systemctl"} {
				body := []byte("#!/bin/sh\nexit 0\n")
				if err := os.WriteFile(filepath.Join(root, "bin", name), body, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			script := provisionScript(t, d, root)
			boot := func() {
				t.Helper()
				c := exec.Command("bash", "-c", script)
				c.Env = append(os.Environ(), "PATH="+filepath.Join(root, "bin")+":"+os.Getenv("PATH"))
				if out, err := c.CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, out)
				}
			}
			keys := filepath.Join(root, "root/.ssh/authorized_keys")
			login := filepath.Join(root, "etc/ssh/sshd_config.d/01-devmachine-local.conf")
			write := func(path, body string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			write(keys, "the image's key\n")
			boot()
			if _, err := os.Stat(keys); !os.IsNotExist(err) {
				t.Fatalf("the first boot left a key for root: %v", err)
			}
			if body, err := os.ReadFile(login); err != nil || !strings.Contains(string(body), "PasswordAuthentication yes") {
				t.Fatalf("the first boot did not open password login: %q, %v", body, err)
			}

			write(keys, "the key setup installed\n")
			write(login, "PasswordAuthentication no\n")
			boot()
			if body, err := os.ReadFile(keys); err != nil || string(body) != "the key setup installed\n" {
				t.Fatalf("a restart changed root's key: %q, %v", body, err)
			}
			if body, err := os.ReadFile(login); err != nil || string(body) != "PasswordAuthentication no\n" {
				t.Fatalf("a restart changed the login settings: %q, %v", body, err)
			}
		})
	}
}
