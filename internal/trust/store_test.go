package trust

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAStoreKeepsItsLogAcrossARestartAndVerifiesItAgain(t *testing.T) {
	n := newNetwork(t)
	dir := t.TempDir()
	s, err := Open(dir, n.anchor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.State(); !errors.Is(err, ErrNoLog) {
		t.Fatalf("a new store has a state: %v", err)
	}
	if err := s.Append(n.log[0]); err != nil {
		t.Fatal(err)
	}
	e := n.write(t, OpAdd, principal("laptop", key(t)), n.alice)
	if err := s.Append(e); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir, n.anchor)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := again.State(); err != nil || st.Next != 2 {
		t.Fatalf("after a restart: %+v %v", st, err)
	}
	if _, err := Open(dir, newNetwork(t).anchor); !errors.Is(err, ErrAnchor) {
		t.Fatalf("a log opened under another anchor: %v", err)
	}
	path := filepath.Join(dir, LogFileName)
	body, _ := os.ReadFile(path)
	tampered := []byte(string(body[:len(body)-20]) + "AAAAAAAAAAAAAAAAAAA\n")
	if err := os.WriteFile(path, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, n.anchor); err == nil {
		t.Fatal("an edited log file opened")
	}
}

func TestAStoreRefusesAnInvalidEntryAndKeepsItsLog(t *testing.T) {
	n := newNetwork(t)
	s, _ := Open(t.TempDir(), n.anchor)
	if err := s.Append(n.log[0]); err != nil {
		t.Fatal(err)
	}
	stranger := key(t)
	e := Entry{Seq: 1, Prev: n.anchor, Time: at, Op: OpAdd, Device: principal("stranger", stranger)}
	_ = e.Sign(stranger)
	if err := s.Append(e); err == nil {
		t.Fatal("a self-signed entry was stored")
	}
	if len(s.Log()) != 1 {
		t.Fatal("the refused entry is in the log")
	}
}

func TestAStoreAdoptsALongerLogAndOrphansTheLosingBranch(t *testing.T) {
	n := newNetwork(t)
	bob := key(t)
	n.write(t, OpAdd, principal("bob", bob), n.alice)
	base := n.state(t)
	a, _ := base.Write(OpAdd, principal("laptop", key(t)), "", n.alice, at)
	b, _ := base.Write(OpAdd, principal("phone", key(t)), "", bob, at)

	hubA, _ := Open(t.TempDir(), n.anchor)
	if changed, err := hubA.Adopt(append(append([]Entry(nil), n.log...), a)); err != nil || !changed {
		t.Fatalf("an empty store did not adopt: %v", err)
	}
	if changed, err := hubA.Adopt(n.log); err != nil || changed {
		t.Fatalf("a shorter log changed the store: %v %v", changed, err)
	}
	changed, err := hubA.Adopt(append(append([]Entry(nil), n.log...), b))
	if err != nil {
		t.Fatal(err)
	}
	ha, _ := a.Hash()
	hb, _ := b.Hash()
	if (hb < ha) != changed {
		t.Fatalf("changed %v, but the smaller hash is %v", changed, hb < ha)
	}
	if changed && len(hubA.Orphans()) != 1 {
		t.Fatal("the losing entry is not kept as an orphan")
	}
}

func TestOrphansAreKeptOnceAndNotWhenBackInTheLog(t *testing.T) {
	n := newNetwork(t)
	a := n.write(t, OpAdd, principal("laptop", key(t)), n.alice)
	b := n.write(t, OpAdd, principal("phone", key(t)), n.alice)
	got := keepOrphans(n.log[:1], []Entry{a}, []Entry{a, b, b})
	if len(got) != 2 {
		t.Fatalf("kept %d, want 2", len(got))
	}
	if got := keepOrphans(n.log, []Entry{a}, []Entry{b}); len(got) != 0 {
		t.Fatalf("kept %d entries the log holds", len(got))
	}
	var many []Entry
	base := n.state(t)
	for i := 0; i < maxOrphans+20; i++ {
		e, err := base.Write(OpAdd, principal("tablet", key(t)), "", n.alice, at)
		if err != nil {
			t.Fatal(err)
		}
		many = append(many, e)
	}
	if got := keepOrphans(n.log, nil, many); len(got) != maxOrphans {
		t.Fatalf("kept %d, want at most %d", len(got), maxOrphans)
	}
}
