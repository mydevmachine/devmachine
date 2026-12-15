package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// The headers a signed request carries.
const (
	KeyHeader       = "Devmachine-Key"
	TimeHeader      = "Devmachine-Time"
	SignatureHeader = "Devmachine-Signature"
	NonceHeader     = "Devmachine-Nonce"
	// BodyHashHeader carries the hex SHA-256 of a body too long to read
	// before answering, such as a file: the signature covers it in place of
	// the body, and whoever keeps the body checks it against it.
	BodyHashHeader = "Devmachine-Body-SHA256"
)

// MaxSkew is how far a request's time may be from the hub's clock. It bounds
// how long a captured request can be replayed.
const MaxSkew = 5 * time.Minute

var (
	// ErrUnsigned means the request carries no signature headers.
	ErrUnsigned = errors.New("the request is not signed")
	// ErrStale means the request's time is too far from the hub's clock.
	ErrStale = errors.New("the request's time is more than 5 minutes from the hub's clock")
	// ErrBadSignature means the signature does not match the request.
	ErrBadSignature = errors.New("the signature does not match the request")
	// ErrReplayed means this exact request was already answered.
	ErrReplayed = errors.New("this request was already sent once: every request needs its own nonce")
)

// Sign sets the signature headers on a request about to be sent.
func Sign(r *http.Request, signer ssh.Signer, body []byte, now time.Time) error {
	at := strconv.FormatInt(now.Unix(), 10)
	nonce, err := newNonce()
	if err != nil {
		return err
	}
	sig, err := signer.Sign(rand.Reader, payload(r.Method, r.URL.RequestURI(), at, nonce, body))
	if err != nil {
		return fmt.Errorf("signing the request: %w", err)
	}
	r.Header.Set(KeyHeader, ssh.FingerprintSHA256(signer.PublicKey()))
	r.Header.Set(TimeHeader, at)
	r.Header.Set(NonceHeader, nonce)
	r.Header.Set(SignatureHeader, base64.StdEncoding.EncodeToString(ssh.Marshal(sig)))
	return nil
}

// Signed says whether the request carries a signature at all.
func Signed(r *http.Request) bool { return r.Header.Get(KeyHeader) != "" }

// Verify returns the device that signed the request. It does not know
// which nonces were used already: a server passes the request through a
// ReplayGuard too.
func Verify(r *http.Request, body []byte, f File, now time.Time) (Device, error) {
	sum := sha256.Sum256(body)
	return verify(r, hex.EncodeToString(sum[:]), f, now)
}

// VerifyHash is Verify for a body still unread: the signature is checked
// against the hash in BodyHashHeader, and the body must then be checked
// against that hash by whoever reads it.
func VerifyHash(r *http.Request, f File, now time.Time) (Device, error) {
	sum := strings.ToLower(r.Header.Get(BodyHashHeader))
	if len(sum) != sha256.Size*2 || strings.Trim(sum, "0123456789abcdef") != "" {
		return Device{}, ErrBadSignature
	}
	return verify(r, sum, f, now)
}

func verify(r *http.Request, sum string, f File, now time.Time) (Device, error) {
	fingerprint, at, encoded := r.Header.Get(KeyHeader), r.Header.Get(TimeHeader), r.Header.Get(SignatureHeader)
	nonce := r.Header.Get(NonceHeader)
	if fingerprint == "" || at == "" || encoded == "" || nonce == "" {
		return Device{}, ErrUnsigned
	}
	if len(nonce) < 16 || len(nonce) > 64 {
		return Device{}, ErrBadSignature
	}
	seconds, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return Device{}, ErrStale
	}
	if skew := now.Sub(time.Unix(seconds, 0)); skew > MaxSkew || skew < -MaxSkew {
		return Device{}, ErrStale
	}
	d, ok := f.Find(fingerprint)
	if !ok {
		return Device{}, ErrUnknownDevice
	}
	pub, err := d.PublicKey()
	if err != nil {
		return Device{}, err
	}
	if err := VerifyBytes(pub, payloadOf(r.Method, r.URL.RequestURI(), at, nonce, sum), encoded); err != nil {
		return Device{}, err
	}
	return d, nil
}

// SignBytes signs data and returns the signature as the base64 of its SSH
// wire form.
func SignBytes(signer ssh.Signer, data []byte) (string, error) {
	sig, err := signer.Sign(rand.Reader, data)
	if err != nil {
		return "", fmt.Errorf("signing: %w", err)
	}
	return base64.StdEncoding.EncodeToString(ssh.Marshal(sig)), nil
}

// VerifyBytes checks a signature SignBytes made.
func VerifyBytes(pub ssh.PublicKey, data []byte, encoded string) error {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return ErrBadSignature
	}
	var sig ssh.Signature
	if err := ssh.Unmarshal(raw, &sig); err != nil {
		return ErrBadSignature
	}
	if err := pub.Verify(data, &sig); err != nil {
		return ErrBadSignature
	}
	return nil
}

func payload(method, uri, at, nonce string, body []byte) []byte {
	sum := sha256.Sum256(body)
	return payloadOf(method, uri, at, nonce, hex.EncodeToString(sum[:]))
}

func payloadOf(method, uri, at, nonce, sum string) []byte {
	return []byte(method + "\n" + uri + "\n" + at + "\n" + nonce + "\n" + sum)
}

func newNonce() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("making a nonce: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// ReplayGuard remembers the nonces seen within MaxSkew of now, which is as
// long as a signed request is accepted at all. Safe for concurrent use.
type ReplayGuard struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// Fresh records key and says whether it was new. Entries older than twice
// MaxSkew are dropped, so the guard never grows past what that window holds.
func (g *ReplayGuard) Fresh(key string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.seen == nil {
		g.seen = map[string]time.Time{}
	}
	for k, at := range g.seen {
		if now.Sub(at) > 2*MaxSkew {
			delete(g.seen, k)
		}
	}
	if _, ok := g.seen[key]; ok {
		return false
	}
	g.seen[key] = now
	return true
}
