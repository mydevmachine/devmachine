// Package auth is the list of devices a Devmachine network trusts, and the
// signature each of them puts on a request to the hub.
//
// A device is known by its SSH key: the same kind of key that already opens
// every machine, so trusting a device is adding one line, and nobody learns a
// new kind of secret.
package auth

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"gopkg.in/yaml.v3"
)

// FileName is the auth file, in the configuration directory.
const FileName = "auth.yml"

// Role is what a device may do.
type Role string

const (
	// Principal operates the network: it reads and changes everything.
	Principal Role = "principal"
	// Sentinel answers for the one machine it runs on, and nothing more.
	Sentinel Role = "sentinel"
)

// ErrUnknownDevice means no device in the file holds that key.
var ErrUnknownDevice = errors.New("no device in " + FileName + " holds this key")

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// Device is one trusted key.
type Device struct {
	Name  string    `yaml:"name"`
	Role  Role      `yaml:"role"`
	Key   string    `yaml:"key"`
	Added time.Time `yaml:"added"`
	// Machine and Workspace narrow a sentinel to one workspace's account on
	// a machine. Without them a sentinel answers for the machine named like
	// itself, as every sentinel did before. A CLI that predates them drops
	// them when it rewrites this file: the sentinel then stands for a
	// machine of its own name, which a workspace sentinel's name never is,
	// so dropping them takes access away and never adds any.
	Machine   string `yaml:"machine,omitempty"`
	Workspace string `yaml:"workspace,omitempty"`
}

// MachineName is the machine a sentinel answers for.
func (d Device) MachineName() string {
	if d.Machine != "" {
		return d.Machine
	}
	return d.Name
}

// File is the whole auth file.
type File struct {
	Format  int      `yaml:"format"`
	Devices []Device `yaml:"devices"`
}

// Fingerprint is the key's SHA256 fingerprint, as ssh-keygen -l prints it.
func (d Device) Fingerprint() (string, error) {
	pub, err := d.PublicKey()
	if err != nil {
		return "", err
	}
	return ssh.FingerprintSHA256(pub), nil
}

// PublicKey parses the device's key.
func (d Device) PublicKey() (ssh.PublicKey, error) {
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(d.Key))
	if err != nil {
		return nil, fmt.Errorf("the key of %s is not a public key: %w", d.Name, err)
	}
	return pub, nil
}

// Find returns the device whose key has this fingerprint.
func (f File) Find(fingerprint string) (Device, bool) {
	for _, d := range f.Devices {
		if got, err := d.Fingerprint(); err == nil && got == fingerprint {
			return d, true
		}
	}
	return Device{}, false
}

// Named returns the device with this name.
func (f File) Named(name string) (Device, bool) {
	for _, d := range f.Devices {
		if d.Name == name {
			return d, true
		}
	}
	return Device{}, false
}

// Add puts a device in the file, refusing a name or a key already there.
func (f *File) Add(d Device) error {
	if !validName.MatchString(d.Name) {
		return fmt.Errorf("%q is not a device name: use letters, numbers, dots, underscores and hyphens", d.Name)
	}
	if d.Role != Principal && d.Role != Sentinel {
		return fmt.Errorf("%q is not a role: use %s or %s", d.Role, Principal, Sentinel)
	}
	if d.Role != Sentinel && (d.Machine != "" || d.Workspace != "") {
		return fmt.Errorf("only a sentinel answers for a machine or a workspace, not %s", d.Name)
	}
	if d.Workspace != "" && (d.Machine == "" || d.Machine == d.Name) {
		return fmt.Errorf("the sentinel of a workspace needs a name of its own and its machine, not %q", d.Name)
	}
	d.Key = strings.TrimSpace(d.Key)
	fingerprint, err := d.Fingerprint()
	if err != nil {
		return err
	}
	if _, taken := f.Named(d.Name); taken {
		return fmt.Errorf("a device named %s is already trusted: remove it first to give it a new key", d.Name)
	}
	if other, taken := f.Find(fingerprint); taken {
		return fmt.Errorf("this key is already trusted as %s", other.Name)
	}
	if d.Workspace != "" {
		for _, other := range f.Devices {
			if other.Workspace == d.Workspace && other.MachineName() == d.Machine {
				return fmt.Errorf("%s already answers for the workspace %s on %s: remove it first", other.Name, d.Workspace, d.Machine)
			}
		}
	}
	f.Devices = append(f.Devices, d)
	return nil
}

// Remove takes a device out, reporting whether it was there.
func (f *File) Remove(name string) bool {
	for i, d := range f.Devices {
		if d.Name == name {
			f.Devices = append(f.Devices[:i], f.Devices[i+1:]...)
			return true
		}
	}
	return false
}

// Read reads the auth file. A missing file trusts nobody.
func Read(dir string) (File, error) {
	f := File{Format: 1}
	path := filepath.Join(dir, FileName)
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := yaml.Unmarshal(body, &f); err != nil {
		return f, fmt.Errorf("parsing %s: %w", path, err)
	}
	if f.Format > FormatFrozen {
		return f, fmt.Errorf("%s is format %d, newer than this CLI knows: update the CLI", path, f.Format)
	}
	return f, nil
}

// FormatFrozen marks an auth file every hub stopped reading, because trust
// moved to the registry. It is still read, for its history, and never
// written again.
const FormatFrozen = 2

// ErrFrozen means the auth file was frozen when trust moved to the
// registry.
var ErrFrozen = errors.New(FileName + " is frozen: trust lives in the registry now. Pin its anchor with " +
	"`devmachine auth join --anchor <hash>` (another device's `auth registry status` prints it), and `auth add` writes there")

// Write replaces the auth file. It holds only public keys, so it is meant to
// be committed with the rest of the configuration.
func Write(dir string, f File) error {
	if f.Format >= FormatFrozen {
		return ErrFrozen
	}
	f.Format = 1
	body, err := yaml.Marshal(f)
	if err != nil {
		return fmt.Errorf("encoding %s: %w", FileName, err)
	}
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// Freeze marks the auth file as no longer read by any hub. It reports
// whether it changed anything.
func Freeze(dir string) (bool, error) {
	f, err := Read(dir)
	if err != nil {
		return false, err
	}
	if f.Format >= FormatFrozen {
		return false, nil
	}
	f.Format = FormatFrozen
	body, err := yaml.Marshal(f)
	if err != nil {
		return false, fmt.Errorf("encoding %s: %w", FileName, err)
	}
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return false, fmt.Errorf("writing %s: %w", path, err)
	}
	return true, nil
}
