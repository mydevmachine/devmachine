package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"gopkg.in/yaml.v3"
)

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func line(s ssh.Signer) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))
}

func trusting(t *testing.T, name string, role Role, s ssh.Signer) File {
	t.Helper()
	var f File
	if err := f.Add(Device{Name: name, Role: role, Key: line(s)}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestAFileWrittenIsReadBack(t *testing.T) {
	dir := t.TempDir()
	s := newSigner(t)
	f := trusting(t, "alice-mac", Principal, s)
	if err := Write(dir, f); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	d, ok := got.Find(ssh.FingerprintSHA256(s.PublicKey()))
	if !ok || d.Name != "alice-mac" || d.Role != Principal {
		t.Fatalf("Find() = %+v, %v", d, ok)
	}
}

func TestAddRefusesADuplicateNameOrKeyAndABadRole(t *testing.T) {
	s := newSigner(t)
	f := trusting(t, "alice-mac", Principal, s)
	if err := f.Add(Device{Name: "alice-mac", Role: Principal, Key: line(newSigner(t))}); err == nil {
		t.Fatal("a second device with the same name was added")
	}
	if err := f.Add(Device{Name: "other", Role: Principal, Key: line(s)}); err == nil {
		t.Fatal("the same key was added twice")
	}
	if err := f.Add(Device{Name: "bob", Role: "admin", Key: line(newSigner(t))}); err == nil {
		t.Fatal("an unknown role was accepted")
	}
	if err := f.Add(Device{Name: "bob", Role: Sentinel, Key: "not a key"}); err == nil {
		t.Fatal("a broken key was accepted")
	}
}

func TestASignedRequestVerifies(t *testing.T) {
	s := newSigner(t)
	f := trusting(t, "server", Sentinel, s)
	now := time.Unix(1_800_000_000, 0)
	body := []byte(`{"version":"1"}`)
	r := httptest.NewRequest("POST", "/v1/sentinel/beat?x=1", nil)
	if err := Sign(r, s, body, now); err != nil {
		t.Fatal(err)
	}
	d, err := Verify(r, body, f, now.Add(time.Minute))
	if err != nil || d.Name != "server" {
		t.Fatalf("Verify() = %+v, %v", d, err)
	}
}

func TestVerifyRefusesWhatDoesNotMatch(t *testing.T) {
	s := newSigner(t)
	f := trusting(t, "server", Sentinel, s)
	now := time.Unix(1_800_000_000, 0)
	cases := map[string]struct {
		path    string
		body    []byte
		checkAt time.Time
		file    File
		want    error
	}{
		"another body":   {"/v1/a", []byte("changed"), now, f, ErrBadSignature},
		"another path":   {"/v1/b", []byte("body"), now, f, ErrBadSignature},
		"too late":       {"/v1/a", []byte("body"), now.Add(MaxSkew + time.Second), f, ErrStale},
		"too early":      {"/v1/a", []byte("body"), now.Add(-MaxSkew - time.Second), f, ErrStale},
		"unknown device": {"/v1/a", []byte("body"), now, File{}, ErrUnknownDevice},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/v1/a", nil)
			if err := Sign(r, s, []byte("body"), now); err != nil {
				t.Fatal(err)
			}
			r.URL.Path = c.path
			if _, err := Verify(r, c.body, c.file, c.checkAt); !errors.Is(err, c.want) {
				t.Fatalf("Verify() = %v; want %v", err, c.want)
			}
		})
	}
	if _, err := Verify(httptest.NewRequest("GET", "/v1/a", nil), nil, f, now); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("an unsigned request: %v; want ErrUnsigned", err)
	}
}

func TestTheReplayGuardForgetsOnlyPastTheWindow(t *testing.T) {
	var g ReplayGuard
	start := time.Unix(1_800_000_000, 0)
	if !g.Fresh("k n1", start) || g.Fresh("k n1", start.Add(MaxSkew)) {
		t.Fatal("a nonce was accepted twice inside the window")
	}
	if !g.Fresh("k n2", start) {
		t.Fatal("another nonce was refused")
	}
	if !g.Fresh("k n1", start.Add(2*MaxSkew+time.Second)) {
		t.Fatal("the guard never forgets")
	}
}

func TestSignBytesAndVerifyBytes(t *testing.T) {
	s := newSigner(t)
	sig, err := SignBytes(s, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyBytes(s.PublicKey(), []byte("hello"), sig); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBytes(s.PublicKey(), []byte("hellO"), sig); err == nil {
		t.Fatal("changed data verified")
	}
	if err := VerifyBytes(newSigner(t).PublicKey(), []byte("hello"), sig); err == nil {
		t.Fatal("another key verified")
	}
}

func TestASignatureOverABodyVerifiesByItsHashBeforeTheBodyIsRead(t *testing.T) {
	s := newSigner(t)
	f := trusting(t, "phone", Principal, s)
	now := time.Unix(1_800_000_000, 0)
	body := []byte("\x89PNG a photo")
	sum := sha256.Sum256(body)
	sign := func(hash string) *http.Request {
		r := httptest.NewRequest("POST", "/v1/workspaces/alice/files?name=a.png", nil)
		if err := Sign(r, s, body, now); err != nil {
			t.Fatal(err)
		}
		r.Header.Set(BodyHashHeader, hash)
		return r
	}
	if d, err := VerifyHash(sign(strings.ToUpper(hex.EncodeToString(sum[:]))), f, now); err != nil || d.Name != "phone" {
		t.Fatalf("VerifyHash() = %+v, %v", d, err)
	}
	other := sha256.Sum256([]byte("another file"))
	for _, hash := range []string{hex.EncodeToString(other[:]), "", "abc", strings.Repeat("g", 64)} {
		if _, err := VerifyHash(sign(hash), f, now); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("hash %q: %v; want ErrBadSignature", hash, err)
		}
	}
}

func TestAFrozenAuthFileIsReadButNeverWritten(t *testing.T) {
	dir := t.TempDir()
	if err := Write(dir, File{Devices: []Device{}}); err != nil {
		t.Fatal(err)
	}
	if changed, err := Freeze(dir); err != nil || !changed {
		t.Fatalf("freeze: %v %v", changed, err)
	}
	if changed, _ := Freeze(dir); changed {
		t.Fatal("a second freeze changed the file")
	}
	f, err := Read(dir)
	if err != nil || f.Format != FormatFrozen {
		t.Fatalf("%+v %v", f, err)
	}
	if err := Write(dir, f); !errors.Is(err, ErrFrozen) {
		t.Fatalf("a frozen file was written: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("format: 3\ndevices: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir); err == nil || !strings.Contains(err.Error(), "update the CLI") {
		t.Fatalf("a newer format was read: %v", err)
	}
}

func TestAWorkspaceSentinelThatLosesItsFieldsStandsForNoMachine(t *testing.T) {
	d := Device{Name: "main.web", Role: Sentinel, Machine: "main", Workspace: "web"}
	body, _ := yaml.Marshal(d)
	var older struct {
		Name string `yaml:"name"`
		Role Role   `yaml:"role"`
	}
	_ = yaml.Unmarshal(body, &older)
	rewritten, _ := yaml.Marshal(older)
	var after Device
	_ = yaml.Unmarshal(rewritten, &after)
	if after.MachineName() != "main.web" || after.Workspace != "" {
		t.Fatalf("after an older CLI rewrote it: machine %q, workspace %q", after.MachineName(), after.Workspace)
	}
	var f File
	if err := f.Add(Device{Name: "main", Role: Sentinel, Machine: "main", Workspace: "web", Key: d.Key}); err == nil {
		t.Fatal("a workspace sentinel named like its machine was taken")
	}
}

func TestOneSentinelPerWorkspace(t *testing.T) {
	var f File
	a, b := line(newSigner(t)), line(newSigner(t))
	if err := f.Add(Device{Name: "main.web", Role: Sentinel, Machine: "main", Workspace: "web", Key: a}); err != nil {
		t.Fatal(err)
	}
	if err := f.Add(Device{Name: "other", Role: Sentinel, Machine: "main", Workspace: "web", Key: b}); err == nil {
		t.Fatal("a second sentinel for web on main was taken")
	}
}
