package trust

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// forkWithAnOldRecoveryKey is the honest log, where the recovery key was
// rotated, and a branch from genesis that the old recovery key signs: it
// adds mallory, then rotates the recovery key to one the attacker holds.
func forkWithAnOldRecoveryKey(t *testing.T) (n *network, honest, fork []Entry) {
	t.Helper()
	n = newNetwork(t)
	genesis := append([]Entry(nil), n.log...)
	next, _, err := NewRecovery()
	if err != nil {
		t.Fatal(err)
	}
	e, err := n.state(t).Write(OpRotateRecovery, nil, PublicLine(next.PublicKey()), n.recovery, at)
	if err != nil {
		t.Fatal(err)
	}
	honest = append(append([]Entry(nil), genesis...), e)
	n.log = genesis
	n.write(t, OpAdd, principal("mallory", key(t)), n.recovery)
	theirs, _, _ := NewRecovery()
	e, err = n.state(t).Write(OpRotateRecovery, nil, PublicLine(theirs.PublicKey()), n.recovery, at)
	if err != nil {
		t.Fatal(err)
	}
	fork = append(n.log, e)
	return n, honest, fork
}

func TestAPinnedStoreWithNoEntriesRefusesABranchThatForkedBeforeItsHead(t *testing.T) {
	n, honest, fork := forkWithAnOldRecoveryKey(t)
	head, err := HeadOf(honest)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := Open(t.TempDir(), n.anchor)
	s.Pin(head)
	if _, err := s.Adopt(fork); !errors.Is(err, ErrNotPinned) {
		t.Fatalf("the fork was adopted: %v", err)
	}
	if changed, err := s.Adopt(honest); err != nil || !changed {
		t.Fatalf("the honest log was refused: %v", err)
	}
	f, _ := s.AuthFile()
	if _, ok := f.Named("mallory"); ok {
		t.Fatal("mallory is trusted")
	}
}

func TestACopyThatHoldsABranchItWasNotDeployedWithGivesWayToOneThatDoes(t *testing.T) {
	n, honest, fork := forkWithAnOldRecoveryKey(t)
	dir := t.TempDir()
	s, _ := Open(dir, n.anchor)
	if _, err := s.Adopt(fork); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Adopt(honest); !errors.Is(err, ErrFork) {
		t.Fatalf("without a pin, both revoking branches should stay a fork: %v", err)
	}
	head, _ := HeadOf(honest)
	s, _ = Open(dir, n.anchor)
	s.Pin(head)
	if changed, err := s.Adopt(honest); err != nil || !changed {
		t.Fatalf("the pinned log did not replace the fork: %v", err)
	}
	f, _ := s.AuthFile()
	if _, ok := f.Named("mallory"); ok {
		t.Fatal("mallory is still trusted")
	}
}

func TestAHeadReadsBack(t *testing.T) {
	h := Head{Seq: 3, Hash: strings.Repeat("a", 64)}
	got, err := ParseHead(h.String())
	if err != nil || got != h {
		t.Fatalf("got %+v %v", got, err)
	}
	for _, bad := range []string{"", "0:" + strings.Repeat("a", 64), "3:abc", "x:" + strings.Repeat("a", 64)} {
		if _, err := ParseHead(bad); err == nil {
			t.Fatalf("%q read as a head", bad)
		}
	}
}

func TestACopyThatDoesNotHoldThePinTrustsNobodyUntilItGivesWay(t *testing.T) {
	n, honest, fork := forkWithAnOldRecoveryKey(t)
	dir := t.TempDir()
	s, _ := Open(dir, n.anchor)
	if _, err := s.Adopt(fork); err != nil {
		t.Fatal(err)
	}
	head, _ := HeadOf(honest)
	s, _ = Open(dir, n.anchor)
	s.Pin(head)
	if f, err := s.AuthFile(); err != nil || len(f.Devices) != 0 {
		t.Fatalf("a copy without the pinned head trusted %+v (%v)", f.Devices, err)
	}
	if _, err := s.State(); !errors.Is(err, ErrNotPinned) {
		t.Fatalf("state: %v", err)
	}
}

func TestAPinnedStoreRefusesAnEntryThatLeavesItWithoutTheHead(t *testing.T) {
	n := newNetwork(t)
	s, _ := Open(t.TempDir(), n.anchor)
	s.Pin(Head{Seq: 2, Hash: strings.Repeat("a", 64)})
	if err := s.Append(n.log[0]); !errors.Is(err, ErrNotPinned) {
		t.Fatalf("the genesis entry was taken by a store pinned past it: %v", err)
	}
}

func TestTheLogIsWrittenWholeAndLeavesNoTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "trust.jsonl")
	if err := writeSynced(path, []byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if err := writeSynced(path, []byte("one\ntwo\n")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "one\ntwo\n" {
		t.Fatalf("got %q", got)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("left behind: %v", entries)
	}
}

func TestAFailedWriteLeavesNoTemporaryFileAndAnOldOneIsSwept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "trust.jsonl")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeSynced(path, []byte("one\n")); err == nil {
		t.Fatal("renamed over a folder")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".trust.jsonl.*")); len(left) != 0 {
		t.Fatalf("a failed write left %v", left)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	old, fresh := filepath.Join(dir, ".trust.jsonl.111"), filepath.Join(dir, ".trust.jsonl.222")
	for _, f := range []string{old, fresh} {
		if err := os.WriteFile(f, []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hour := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, hour, hour); err != nil {
		t.Fatal(err)
	}
	sweepTemporary(path, time.Now())
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("a crash's leftover stayed")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("a write that may still be running was removed")
	}
}
