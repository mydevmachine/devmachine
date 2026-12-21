package layer

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
)

var at = time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func trusting(t *testing.T, role auth.Role, signers ...ssh.Signer) auth.File {
	t.Helper()
	var f auth.File
	for i, s := range signers {
		if err := f.Add(auth.Device{Name: "d" + string(rune('a'+i)), Role: role, Key: string(ssh.MarshalAuthorizedKey(s.PublicKey()))}); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func next(t *testing.T, before *Layer, s ssh.Signer, body string) Layer {
	t.Helper()
	var parents []Layer
	if before != nil {
		parents = append(parents, *before)
	}
	l, err := Next(map[string]string{"private.yml": body}, s, at, parents...)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestALayerIsTakenOnlyFromATrustedPrincipalAndUnchanged(t *testing.T) {
	alice, mallory := newSigner(t), newSigner(t)
	trust := trusting(t, auth.Principal, alice)
	l := next(t, nil, alice, "domain: example.com\n")
	if err := l.Verify(trust); err != nil {
		t.Fatal(err)
	}
	changed := l
	changed.Files = map[string]string{"private.yml": "domain: example.org\n"}
	raised := l
	raised.Version = 9
	stolen := next(t, nil, mallory, "x")
	stolen.By = l.By
	for name, bad := range map[string]Layer{"changed": changed, "raised": raised, "a stranger's": next(t, nil, mallory, "x"), "a borrowed name": stolen} {
		if err := bad.Verify(trust); !errors.Is(err, ErrNotPrincipal) {
			t.Errorf("%s layer: %v", name, err)
		}
	}
	if err := l.Verify(trusting(t, auth.Sentinel, alice)); !errors.Is(err, ErrNotPrincipal) {
		t.Errorf("a sentinel's layer: %v", err)
	}
	newer := l
	newer.Format = Format + 1
	if err := newer.Verify(trust); err == nil || !strings.Contains(err.Error(), "update the CLI") {
		t.Errorf("a newer format: %v", err)
	}
}

func TestAStoreTakesOnlyWhatFollowsWhatItHolds(t *testing.T) {
	alice := newSigner(t)
	trust := trusting(t, auth.Principal, alice)
	dir := t.TempDir()
	s := Open(dir)
	if held, err := s.Held(); held != nil || err != nil {
		t.Fatal(held, err)
	}
	one := next(t, nil, alice, "a: 1\n")
	two := next(t, &one, alice, "a: 2\n")
	three := next(t, &two, alice, "a: 3\n")
	aside := next(t, &one, alice, "a: 9\n")
	for _, l := range []Layer{one, three, three} {
		if err := s.Put(l, trust); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Put(two, trust); !errors.Is(err, ErrOlder) {
		t.Fatalf("going back: %v", err)
	}
	if err := s.Put(aside, trust); !errors.Is(err, ErrConflict) {
		t.Fatalf("a branch: %v", err)
	}
	held, err := Open(dir).Held()
	if err != nil || held.Hash() != three.Hash() {
		t.Fatal(held, err)
	}
	if err := held.Verify(trust); err != nil {
		t.Fatalf("read back from disk: %v", err)
	}
	info, _ := os.Stat(filepath.Join(dir, FileName))
	if info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
}

func TestTwoHubsSettleOnTheSameLayer(t *testing.T) {
	alice := newSigner(t)
	trust := trusting(t, auth.Principal, alice)
	one := next(t, nil, alice, "a: 1\n")
	left, right := next(t, &one, alice, "a: 2\n"), next(t, &one, alice, "a: 3\n")
	a, b := Open(t.TempDir()), Open(t.TempDir())
	if err := a.Put(left, trust); err != nil {
		t.Fatal(err)
	}
	if err := b.Put(right, trust); err != nil {
		t.Fatal(err)
	}
	ca, err := a.Adopt(right, trust)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := b.Adopt(left, trust)
	if err != nil {
		t.Fatal(err)
	}
	ha, _ := a.Held()
	hb, _ := b.Held()
	if ha.Hash() != hb.Hash() || ca == cb {
		t.Fatal("the hubs hold different layers")
	}
	if changed, err := a.Adopt(one, trust); changed || err != nil {
		t.Fatal("an older copy was adopted", err)
	}
}

func TestMergeJoinsWhatEachSideChanged(t *testing.T) {
	base := map[string]string{"private.yml": `
domain: example.com
machines:
  - {name: main, hosts: [203.0.113.10], port: 22}
  - {name: old, hosts: [203.0.113.11]}
`}
	ours := map[string]string{"private.yml": `
domain: example.com
machines:
  - {name: main, hosts: [203.0.113.10], port: 2222}
  - {name: old, hosts: [203.0.113.11]}
  - {name: mine, hosts: [203.0.113.12]}
`}
	theirs := map[string]string{"private.yml": `
domain: example.org
machines:
  - {name: main, hosts: [203.0.113.20], port: 22}
  - {name: theirs, hosts: [203.0.113.13]}
`, "later.yml": "kept"}
	got, err := Merge(base, ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	body := got["private.yml"]
	for _, want := range []string{"example.org", "2222", "203.0.113.20", "name: mine", "name: theirs"} {
		if !strings.Contains(body, want) {
			t.Errorf("lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "name: old") || strings.Count(body, "name: main") != 1 || got["later.yml"] != "kept" {
		t.Errorf("merged wrong:\n%v", got)
	}
}

func TestMergeRefusesAFieldBothSidesChanged(t *testing.T) {
	entry := func(host string) map[string]string {
		return map[string]string{"private.yml": "machines:\n  - {name: main, hosts: [" + host + "]}\n"}
	}
	_, err := Merge(entry("203.0.113.1"), entry("203.0.113.2"), entry("203.0.113.3"))
	var conflict ConflictError
	if !errors.As(err, &conflict) || len(conflict.Fields) != 1 || conflict.Fields[0] != "private.yml.machines.main.hosts" {
		t.Fatal(err)
	}
	// Removed on one side and changed on the other is a conflict too.
	gone := map[string]string{"private.yml": "machines: []\n"}
	if _, err := Merge(entry("203.0.113.1"), gone, entry("203.0.113.3")); !errors.As(err, &conflict) {
		t.Fatalf("a removal over a change: %v", err)
	}
	same, err := Merge(entry("203.0.113.1"), gone, entry("203.0.113.1"))
	if err != nil || strings.Contains(same["private.yml"], "main") {
		t.Fatal(same, err)
	}
}

func TestAVersionWithTwoParentsSettlesTwoMadeApart(t *testing.T) {
	alice := newSigner(t)
	trust := trusting(t, auth.Principal, alice)
	one := next(t, nil, alice, "a: 1\n")
	left, right := next(t, &one, alice, "a: 2\n"), next(t, &one, alice, "a: 3\n")
	both, err := Next(left.Files, alice, at, left, right)
	if err != nil {
		t.Fatal(err)
	}
	for _, before := range []Layer{left, right} {
		s := Open(t.TempDir())
		if err := s.Set(before); err != nil {
			t.Fatal(err)
		}
		if err := s.Put(both, trust); err != nil {
			t.Fatal(err)
		}
	}
	if !both.Follows(one) {
		t.Fatal("the common ancestor was forgotten")
	}
}

func TestMergeKeepsTheOrderOfTheSideThatMovedEntries(t *testing.T) {
	list := func(entries string) map[string]string { return map[string]string{"f": "l:\n" + entries} }
	base := list("  - {name: a, v: 1}\n  - {name: b, v: 1}\n")
	moved := list("  - {name: b, v: 1}\n  - {name: a, v: 1}\n")
	edited := list("  - {name: a, v: 2}\n  - {name: b, v: 1}\n  - {name: c, v: 1}\n")
	for _, sides := range [][2]map[string]string{{moved, edited}, {edited, moved}} {
		got, err := Merge(base, sides[0], sides[1])
		if err != nil {
			t.Fatal(err)
		}
		f := got["f"]
		if strings.Index(f, "name: b") > strings.Index(f, "name: a") || !strings.Contains(f, "v: 2") || !strings.Contains(f, "name: c") {
			t.Fatalf("merged:\n%s", f)
		}
	}
}

func TestALayerWithPackageSettingsIsFormatTwoAndTheSettingsListIsJoined(t *testing.T) {
	s := newSigner(t)
	one, err := Next(map[string]string{"private.yml": "format: 1\ndomain: example.com\n"}, s, time.Now())
	if err != nil || one.Format != 1 {
		t.Fatalf("format %d %v", one.Format, err)
	}
	two, err := Next(map[string]string{"private.yml": "format: 2\nprivate_settings: [gate.from]\n"}, s, time.Now(), one)
	if err != nil || two.Format != 2 {
		t.Fatalf("format %d %v", two.Format, err)
	}
	base := map[string]string{"private.yml": "format: 2\nprivate_settings: [a.x]\n"}
	ours := map[string]string{"private.yml": "format: 2\nprivate_settings: [a.x, b.y]\n"}
	theirs := map[string]string{"private.yml": "format: 2\nprivate_settings: [a.x, c.z]\n"}
	got, err := Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("two devices adding a setting each conflicted: %v", err)
	}
	if !strings.Contains(got["private.yml"], "b.y") || !strings.Contains(got["private.yml"], "c.z") {
		t.Fatalf("merged:\n%s", got["private.yml"])
	}
}
