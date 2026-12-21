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
	"gopkg.in/yaml.v3"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
)

// Format is the newest version of the document this CLI reads. A layer is
// format 1 unless its private.yml holds package settings: then it is 2, so a
// CLI from before refuses it when it arrives, with a message to update.
const Format = 2

// maxAncestors bounds how many earlier versions a layer names. A copy older
// than that is treated as one made apart from the new one.
const maxAncestors = 2000

// maxVersion keeps a version far from where adding one would wrap.
const maxVersion = 1 << 52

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
	// Half of it is enough to name a version, and layers list many.
	return hex.EncodeToString(sum[:16])
}

// Next signs files as the version after every one of parents, or as the
// first one. More than one parent settles versions made apart: a hub that
// holds any of them takes the new one.
func Next(files map[string]string, signer ssh.Signer, now time.Time, parents ...Layer) (Layer, error) {
	l := Layer{Format: formatOf(files), Version: 1, Time: now.UTC(), By: ssh.FingerprintSHA256(signer.PublicKey()), Files: files}
	add := func(hash string) {
		if len(l.Ancestors) < maxAncestors && !slices.Contains(l.Ancestors, hash) {
			l.Ancestors = append(l.Ancestors, hash)
		}
	}
	for _, p := range parents {
		l.Version = max(l.Version, p.Version+1)
		add(p.Hash())
	}
	for _, p := range parents {
		for _, h := range p.Ancestors {
			add(h)
		}
	}
	body, err := l.signed()
	if err != nil {
		return Layer{}, err
	}
	l.Signature, err = auth.SignBytes(signer, body)
	return l, err
}

// formatOf is 2 when the private.yml among files says format 2, else 1.
func formatOf(files map[string]string) int {
	var head struct {
		Format int `yaml:"format"`
	}
	if yaml.Unmarshal([]byte(files["private.yml"]), &head) == nil && head.Format >= 2 {
		return 2
	}
	return 1
}

// Verify checks that a principal in devices signed the layer.
func (l Layer) Verify(devices auth.File) error {
	if l.Format > Format {
		return fmt.Errorf("the private layer is format %d, newer than this CLI reads: update the CLI", l.Format)
	}
	if l.Version < 1 || l.Version > maxVersion {
		return errors.New("the private layer has no usable version")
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
