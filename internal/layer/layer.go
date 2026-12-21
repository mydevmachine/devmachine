// Package layer is the private layer of a split configuration as it travels
// between devices and hubs: the files that stay out of git, signed by the
// principal that last changed them, with a version so that nobody goes back
// to an older one in silence.
//
// A hub stores a layer and hands it out. It cannot write one: every reader
// checks the signature against the devices it trusts.
package layer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
)

// Format is the version of the document this CLI reads and writes.
const Format = 1

// maxAncestors bounds how many earlier versions a layer names. A copy older
// than that is replaced as if it had nothing to do with the new one.
const maxAncestors = 200

// context keeps a layer's signature from ever passing for the signature of
// something else made with the same key.
const context = "devmachine private layer v1\n"

var (
	// ErrConflict means the layer does not follow the one already held:
	// another device published first.
	ErrConflict = errors.New("another device changed the private layer first")
	// ErrOlder means a copy is older than the one already held.
	ErrOlder = errors.New("this private layer is older than the one already held")
	// ErrNotPrincipal means the layer is not signed by a trusted principal.
	ErrNotPrincipal = errors.New("the private layer is not signed by a principal this network trusts")
)

// Layer is one version of the private layer.
type Layer struct {
	Format  int `json:"format"`
	Version int `json:"version"`
	// Ancestors are the hashes of the versions before this one, newest first.
	Ancestors []string  `json:"ancestors,omitempty"`
	Time      time.Time `json:"time"`
	// By is the fingerprint of the principal's key that signed it.
	By string `json:"by"`
	// Files are the private files by name. A name a release does not know is
	// kept, so an older CLI never drops what a newer one added.
	Files     map[string]string `json:"files"`
	Signature string            `json:"signature,omitempty"`
}

func (l Layer) signed() ([]byte, error) {
	l.Signature = ""
	l.Time = l.Time.UTC()
	body, err := json.Marshal(l)
	if err != nil {
		return nil, fmt.Errorf("encoding the private layer: %w", err)
	}
	return append([]byte(context), body...), nil
}

// Hash names this version.
func (l Layer) Hash() string {
	body, err := l.signed()
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// Next signs files as the version after before, or as the first one.
func Next(before *Layer, files map[string]string, signer ssh.Signer, now time.Time) (Layer, error) {
	l := Layer{Format: Format, Version: 1, Time: now.UTC(), By: ssh.FingerprintSHA256(signer.PublicKey()), Files: files}
	if before != nil {
		l.Version = before.Version + 1
		l.Ancestors = append([]string{before.Hash()}, before.Ancestors...)
		if len(l.Ancestors) > maxAncestors {
			l.Ancestors = l.Ancestors[:maxAncestors]
		}
	}
	body, err := l.signed()
	if err != nil {
		return Layer{}, err
	}
	l.Signature, err = auth.SignBytes(signer, body)
	return l, err
}

// Verify checks that a principal in devices signed the layer.
func (l Layer) Verify(devices auth.File) error {
	if l.Format > Format {
		return fmt.Errorf("the private layer is format %d, newer than this CLI reads: update the CLI", l.Format)
	}
	if l.Version < 1 {
		return errors.New("the private layer has no version")
	}
	d, ok := devices.Find(l.By)
	if !ok || d.Role != auth.Principal {
		return ErrNotPrincipal
	}
	pub, err := d.PublicKey()
	if err != nil {
		return err
	}
	body, err := l.signed()
	if err != nil {
		return err
	}
	if err := auth.VerifyBytes(pub, body, l.Signature); err != nil {
		return ErrNotPrincipal
	}
	return nil
}

// Follows says whether l was made from other, directly or not.
func (l Layer) Follows(other Layer) bool {
	return l.Version > other.Version && slices.Contains(l.Ancestors, other.Hash())
}

// Name says which version it is, for a person.
func (l Layer) Name() string {
	h := l.Hash()
	return fmt.Sprintf("version %d (%s)", l.Version, h[:min(12, len(h))])
}

// SameFiles says whether two sets of files hold the same text.
func SameFiles(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for name, body := range a {
		other, ok := b[name]
		if !ok || strings.TrimSpace(other) != strings.TrimSpace(body) {
			return false
		}
	}
	return true
}
