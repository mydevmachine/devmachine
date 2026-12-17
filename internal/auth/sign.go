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
	"time"

	"golang.org/x/crypto/ssh"
)

// The headers a signed request carries.
const (
	KeyHeader       = "Devmachine-Key"
	TimeHeader      = "Devmachine-Time"
	SignatureHeader = "Devmachine-Signature"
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
)

// Sign sets the signature headers on a request about to be sent.
func Sign(r *http.Request, signer ssh.Signer, body []byte, now time.Time) error {
	at := strconv.FormatInt(now.Unix(), 10)
	sig, err := signer.Sign(rand.Reader, payload(r.Method, r.URL.RequestURI(), at, body))
	if err != nil {
		return fmt.Errorf("signing the request: %w", err)
	}
	r.Header.Set(KeyHeader, ssh.FingerprintSHA256(signer.PublicKey()))
	r.Header.Set(TimeHeader, at)
	r.Header.Set(SignatureHeader, base64.StdEncoding.EncodeToString(ssh.Marshal(sig)))
	return nil
}

// Signed says whether the request carries a signature at all.
func Signed(r *http.Request) bool { return r.Header.Get(KeyHeader) != "" }

// Verify returns the device that signed the request.
func Verify(r *http.Request, body []byte, f File, now time.Time) (Device, error) {
	fingerprint, at, encoded := r.Header.Get(KeyHeader), r.Header.Get(TimeHeader), r.Header.Get(SignatureHeader)
	if fingerprint == "" || at == "" || encoded == "" {
		return Device{}, ErrUnsigned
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
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return Device{}, ErrBadSignature
	}
	var sig ssh.Signature
	if err := ssh.Unmarshal(raw, &sig); err != nil {
		return Device{}, ErrBadSignature
	}
	if err := pub.Verify(payload(r.Method, r.URL.RequestURI(), at, body), &sig); err != nil {
		return Device{}, ErrBadSignature
	}
	return d, nil
}

func payload(method, uri, at string, body []byte) []byte {
	sum := sha256.Sum256(body)
	return []byte(method + "\n" + uri + "\n" + at + "\n" + hex.EncodeToString(sum[:]))
}
