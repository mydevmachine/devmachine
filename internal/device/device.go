// Package device holds what belongs to this computer and never to the
// configuration repository: which machine of the configuration it is, the
// name it goes by in a network, and its own key.
//
// The configuration is shared by every device that operates the network, so a
// value that differs from one device to the next cannot live in it.
package device

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"
	"gopkg.in/yaml.v3"
)

const (
	// EnvVar names the state directory in place of the default.
	EnvVar = "DEVMACHINE_STATE"
	// FileName is the device's own settings, inside the state directory.
	FileName = "device.yml"
	// KeyFileName is the device's private key, inside the state directory.
	KeyFileName = "id_ed25519"
)

// State is what this device says about itself.
type State struct {
	// Name is how this device is known in the network's auth file.
	Name string `yaml:"name,omitempty"`
	// Self names the machine of the configuration this device is. Nil means
	// the device never said, and the configuration's own `self: true` still
	// counts; an empty string means this device is no machine at all.
	Self *string `yaml:"self,omitempty"`
}

// Dir is the state directory: EnvVar, then XDG_STATE_HOME, then
// ~/.local/state/devmachine.
func Dir() (string, error) {
	if v := os.Getenv(EnvVar); v != "" {
		return v, nil
	}
	if v := os.Getenv("XDG_STATE_HOME"); v != "" {
		return filepath.Join(v, "devmachine"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding the home directory: %w", err)
	}
	return filepath.Join(home, ".local", "state", "devmachine"), nil
}

// Load reads the device file. A missing file is the zero State.
func Load(dir string) (State, error) {
	var s State
	path := filepath.Join(dir, FileName)
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := yaml.Unmarshal(body, &s); err != nil {
		return s, fmt.Errorf("parsing %s: %w", path, err)
	}
	return s, nil
}

// Save writes the device file, readable only by its owner.
func Save(dir string, s State) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	body, err := yaml.Marshal(s)
	if err != nil {
		return fmt.Errorf("encoding the device file: %w", err)
	}
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// Key returns the device's key, making it on first use.
func Key(dir string) (ssh.Signer, error) {
	path := filepath.Join(dir, KeyFileName)
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		body, err = newKey(dir, path)
	}
	if err != nil {
		return nil, fmt.Errorf("reading the device key %s: %w", path, err)
	}
	signer, err := ssh.ParsePrivateKey(body)
	if err != nil {
		return nil, fmt.Errorf("parsing the device key %s: %w", path, err)
	}
	return signer, nil
}

// PublicKey is the device key as one authorized_keys line.
func PublicKey(dir string) (string, error) {
	signer, err := Key(dir)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))), nil
}

func newKey(dir, path string) ([]byte, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating %s: %w", dir, err)
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("making a key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(private, "devmachine device")
	if err != nil {
		return nil, fmt.Errorf("encoding the key: %w", err)
	}
	body := pem.EncodeToMemory(block)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return nil, fmt.Errorf("writing %s: %w", path, err)
	}
	return body, nil
}
