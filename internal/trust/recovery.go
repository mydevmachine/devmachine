package trust

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// recoveryPrefix starts the one line a person keeps for the recovery key.
const recoveryPrefix = "devmachine-recovery-1:"

// ErrRecoveryLine means the line given is not a recovery key, or was copied
// wrong: the line carries a checksum.
var ErrRecoveryLine = errors.New("not a recovery key line, or it was copied wrong")

// NewRecovery makes a recovery key. The line is for the person to keep and
// is never written anywhere by the CLI.
func NewRecovery() (signer ssh.Signer, line string, err error) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", fmt.Errorf("making the recovery key: %w", err)
	}
	signer, err = ssh.NewSignerFromKey(private)
	if err != nil {
		return nil, "", err
	}
	return signer, recoveryLine(private.Seed()), nil
}

func recoveryLine(seed []byte) string {
	sum := sha256.Sum256(seed)
	return recoveryPrefix + base64.RawURLEncoding.EncodeToString(append(append([]byte(nil), seed...), sum[:4]...))
}

// ParseRecovery reads a recovery key line back into a key.
func ParseRecovery(line string) (ssh.Signer, error) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, recoveryPrefix) {
		return nil, ErrRecoveryLine
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(line, recoveryPrefix))
	if err != nil || len(raw) != ed25519.SeedSize+4 {
		return nil, ErrRecoveryLine
	}
	seed, check := raw[:ed25519.SeedSize], raw[ed25519.SeedSize:]
	sum := sha256.Sum256(seed)
	if !bytes.Equal(sum[:4], check) {
		return nil, ErrRecoveryLine
	}
	return ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(seed))
}

// PublicLine is a key as one authorized_keys line, the form entries use.
func PublicLine(pub ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
}

// Genesis writes entry 0 for a new registry: principal is the first
// device, signed by its own key and by the recovery key. Its hash is the
// anchor.
func Genesis(principal Device, signer, recovery ssh.Signer, at time.Time) (Entry, string, error) {
	e := Entry{Seq: 0, Time: at.UTC(), Op: OpGenesis, Device: &principal, Recovery: PublicLine(recovery.PublicKey())}
	if err := e.Sign(signer); err != nil {
		return Entry{}, "", err
	}
	if err := e.SignRecovery(recovery); err != nil {
		return Entry{}, "", err
	}
	anchor, err := e.Hash()
	if err != nil {
		return Entry{}, "", err
	}
	if _, err := Replay(anchor, []Entry{e}); err != nil {
		return Entry{}, "", err
	}
	return e, anchor, nil
}

// Write writes the entry that follows s, signed by signer, and checks it is
// valid there.
func (s State) Write(op Op, d *Device, recovery string, signer ssh.Signer, at time.Time) (Entry, error) {
	e := Entry{Seq: s.Next, Prev: s.Head, Time: at.UTC(), Op: op, Device: d, Recovery: recovery}
	if err := e.Sign(signer); err != nil {
		return Entry{}, err
	}
	if err := s.Check(e); err != nil {
		return Entry{}, err
	}
	return e, nil
}
