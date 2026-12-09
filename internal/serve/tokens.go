package serve

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Client is one program allowed to call, and the SHA-256 of its token. The
// token itself is shown once, when it is made, and kept nowhere.
type Client struct {
	Name string
	Hash [sha256.Size]byte
}

const hashPrefix = "sha256:"

var (
	// ErrClientExists means the name already has a token.
	ErrClientExists = errors.New("a client with that name already has a token")
	clientName      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)
)

// ValidClientName says whether name can name a client.
func ValidClientName(name string) bool { return clientName.MatchString(name) }

// OneToken is the clients of a server given a single token, as from the
// environment.
func OneToken(token string) func() ([]Client, error) {
	clients := []Client{{Name: "default", Hash: sha256.Sum256([]byte(token))}}
	return func() ([]Client, error) { return clients, nil }
}

// FromFile reads the clients again on each call, so a token made or taken
// away is in force on the next request, with no restart.
func FromFile(path string) func() ([]Client, error) {
	return func() ([]Client, error) { return ReadTokens(path) }
}

// ReadTokens reads a token file: one client per line, as `name sha256:<hex>`.
// A line that is one bare token of MinTokenLength or more is the client
// "default", so a file made by hand with `openssl rand -hex 32` works.
func ReadTokens(path string) ([]Client, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("reading the token file: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s can be read by other accounts: run `chmod 600 %s`", path, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading the token file: %w", err)
	}
	var clients []Client
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; scanner.Scan(); n++ {
		fields := strings.Fields(scanner.Text())
		switch {
		case len(fields) == 0 || strings.HasPrefix(fields[0], "#"):
		case len(fields) == 1:
			if err := CheckToken(fields[0]); err != nil {
				return nil, fmt.Errorf("%s line %d: %w", path, n, err)
			}
			clients = append(clients, Client{Name: "default", Hash: sha256.Sum256([]byte(fields[0]))})
		case len(fields) == 2 && strings.HasPrefix(fields[1], hashPrefix):
			raw, err := hex.DecodeString(strings.TrimPrefix(fields[1], hashPrefix))
			if err != nil || len(raw) != sha256.Size || !ValidClientName(fields[0]) {
				return nil, fmt.Errorf("%s line %d is not `name sha256:<64 hex digits>`", path, n)
			}
			c := Client{Name: fields[0]}
			copy(c.Hash[:], raw)
			clients = append(clients, c)
		default:
			return nil, fmt.Errorf("%s line %d is not `name sha256:<64 hex digits>`", path, n)
		}
	}
	return clients, nil
}

// AddToken makes a token for a new client, records its hash, and returns the
// token: the only time it exists in the clear.
func AddToken(path, name string) (string, error) {
	if !ValidClientName(name) {
		return "", errors.New("a client name starts with a letter or digit and holds up to 40 letters, digits, ., _ and -")
	}
	clients, err := readOrNone(path)
	if err != nil {
		return "", err
	}
	for _, c := range clients {
		if c.Name == name {
			return "", fmt.Errorf("%w: %s", ErrClientExists, name)
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("making the token: %w", err)
	}
	token := hex.EncodeToString(raw)
	clients = append(clients, Client{Name: name, Hash: sha256.Sum256([]byte(token))})
	return token, writeTokens(path, clients)
}

// RemoveToken takes a client's token away and says whether there was one.
func RemoveToken(path, name string) (bool, error) {
	clients, err := readOrNone(path)
	if err != nil {
		return false, err
	}
	kept := clients[:0]
	for _, c := range clients {
		if c.Name != name {
			kept = append(kept, c)
		}
	}
	if len(kept) == len(clients) {
		return false, nil
	}
	return true, writeTokens(path, kept)
}

func readOrNone(path string) ([]Client, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return ReadTokens(path)
}

// writeTokens replaces the file whole, through a rename, so a server reading
// it never sees half of it. A bare token read as "default" is written back as
// its hash: the file never keeps a token in the clear once this has run.
func writeTokens(path string, clients []Client) error {
	var b strings.Builder
	for _, c := range clients {
		fmt.Fprintf(&b, "%s %s%s\n", c.Name, hashPrefix, hex.EncodeToString(c.Hash[:]))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("making the token file's folder: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tokens-*")
	if err != nil {
		return fmt.Errorf("writing the token file: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(b.String()); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing the token file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing the token file: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("writing the token file: %w", err)
	}
	return nil
}

// who finds the client a token belongs to. Every client is compared, so the
// time taken does not say which one matched.
func who(clients []Client, token string) (string, bool) {
	given := sha256.Sum256([]byte(token))
	name, found := "", false
	for _, c := range clients {
		if subtle.ConstantTimeCompare(given[:], c.Hash[:]) == 1 {
			name, found = c.Name, true
		}
	}
	return name, found
}
