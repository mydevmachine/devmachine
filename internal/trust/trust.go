// Package trust is the trust registry: an append-only, signed log of the
// devices a network trusts, verified from an anchor kept outside git.
//
// Nothing here decides who is trusted by reading a file somebody could
// push. A device is trusted when replaying the log from its first entry,
// whose hash is the pinned anchor, says so. See
// docs/how-it-works/the-trust-registry.md for the design and its review
// status.
package trust

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
)

// Op is what an entry does.
type Op string

// The operations: genesis starts a log, add and remove change who is
// trusted, rotate-recovery replaces the recovery key.
const (
	OpGenesis        Op = "genesis"
	OpAdd            Op = "add"
	OpRemove         Op = "remove"
	OpRotateRecovery Op = "rotate-recovery"
)

// signingContext is put in front of every signed payload, so a signature
// made for the log can never pass for a request signature, or the reverse.
const signingContext = "devmachine-trust-v1\n"

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// Device is a device as an entry names it.
type Device struct {
	Name    string    `json:"name"`
	Role    auth.Role `json:"role"`
	Machine string    `json:"machine,omitempty"`
	// Workspace narrows a sentinel to one workspace's account on Machine.
	Workspace string `json:"workspace,omitempty"`
	Key       string `json:"key"`
}

// Entry is one change to the set of trusted devices.
type Entry struct {
	Seq         int       `json:"seq"`
	Prev        string    `json:"prev"`
	Time        time.Time `json:"time"`
	Op          Op        `json:"op"`
	Device      *Device   `json:"device,omitempty"`
	Recovery    string    `json:"recovery,omitempty"`
	By          string    `json:"by"`
	Sig         string    `json:"sig,omitempty"`
	RecoverySig string    `json:"recovery_sig,omitempty"`
}

// Errors a caller tells apart.
var (
	ErrAnchor   = errors.New("the log does not start at the pinned anchor")
	ErrConflict = errors.New("the entry does not extend the log's head")
	ErrRewrite  = errors.New("the log does not contain the history already seen")
	ErrFork     = errors.New("both branches of a fork remove a device or rotate the recovery key: settle it with `devmachine auth registry resolve`")
)

// SigningBytes is what the signatures cover: the entry without either
// signature, as canonical JSON, after the signing context.
func (e Entry) SigningBytes() ([]byte, error) {
	e.Sig, e.RecoverySig = "", ""
	body, err := canonical(e)
	if err != nil {
		return nil, err
	}
	return append([]byte(signingContext), body...), nil
}

// Hash is the SHA-256 of the whole entry, signatures included, as
// canonical JSON. The next entry's Prev, and for entry 0 the anchor.
func (e Entry) Hash() (string, error) {
	body, err := canonical(e)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

// canonical is JSON with object keys sorted and no insignificant space.
// encoding/json writes struct fields in declaration order, so the entry is
// decoded into a generic value first, whose maps it writes sorted.
func canonical(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var generic any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&generic); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(generic); err != nil {
		return nil, err
	}
	return bytes.TrimRight(out.Bytes(), "\n"), nil
}

// Sign fills By and Sig with signer's fingerprint and signature.
func (e *Entry) Sign(signer ssh.Signer) error {
	e.By = ssh.FingerprintSHA256(signer.PublicKey())
	data, err := e.SigningBytes()
	if err != nil {
		return err
	}
	e.Sig, err = auth.SignBytes(signer, data)
	return err
}

// SignRecovery fills RecoverySig, the recovery key's own signature on a
// genesis entry.
func (e *Entry) SignRecovery(recovery ssh.Signer) error {
	data, err := e.SigningBytes()
	if err != nil {
		return err
	}
	e.RecoverySig, err = auth.SignBytes(recovery, data)
	return err
}

func parseKey(line string) (ssh.PublicKey, error) {
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(line)))
	if err != nil {
		return nil, fmt.Errorf("not a public key: %w", err)
	}
	if pub.Type() != ssh.KeyAlgoED25519 {
		return nil, fmt.Errorf("a %s key: the registry takes ed25519 keys only", pub.Type())
	}
	return pub, nil
}

// verify checks sig, and that it is written the one way it can be: the
// hash covers the signature's text, so a second encoding of the same
// signature would make the same entry look like another one.
func verify(pub ssh.PublicKey, e Entry, sig string) error {
	raw, err := base64.StdEncoding.DecodeString(sig)
	if err != nil {
		return auth.ErrBadSignature
	}
	var parsed ssh.Signature
	if err := ssh.Unmarshal(raw, &parsed); err != nil {
		return auth.ErrBadSignature
	}
	if parsed.Format != ssh.KeyAlgoED25519 || len(parsed.Blob) != ed25519.SignatureSize || len(parsed.Rest) != 0 ||
		base64.StdEncoding.EncodeToString(ssh.Marshal(&parsed)) != sig {
		return auth.ErrBadSignature
	}
	data, err := e.SigningBytes()
	if err != nil {
		return err
	}
	return auth.VerifyBytes(pub, data, sig)
}
