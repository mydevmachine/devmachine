package trust

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
)

var at = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

func key(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func principal(name string, s ssh.Signer) *Device {
	return &Device{Name: name, Role: auth.Principal, Key: PublicLine(s.PublicKey())}
}

type network struct {
	anchor   string
	log      []Entry
	alice    ssh.Signer
	recovery ssh.Signer
	line     string
}

func newNetwork(t *testing.T) *network {
	t.Helper()
	n := &network{alice: key(t)}
	var err error
	n.recovery, n.line, err = NewRecovery()
	if err != nil {
		t.Fatal(err)
	}
	g, anchor, err := Genesis(*principal("alice", n.alice), n.alice, n.recovery, at)
	if err != nil {
		t.Fatal(err)
	}
	n.anchor, n.log = anchor, []Entry{g}
	return n
}

func (n *network) state(t *testing.T) State {
	t.Helper()
	s, err := Replay(n.anchor, n.log)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (n *network) write(t *testing.T, op Op, d *Device, by ssh.Signer) Entry {
	t.Helper()
	e, err := n.state(t).Write(op, d, "", by, at)
	if err != nil {
		t.Fatal(err)
	}
	n.log = append(n.log, e)
	return e
}

func TestAPrincipalAddsADeviceAndTheLogReplaysToIt(t *testing.T) {
	n := newNetwork(t)
	laptop := key(t)
	n.write(t, OpAdd, principal("laptop", laptop), n.alice)
	n.write(t, OpAdd, &Device{Name: "main-sentinel", Role: auth.Sentinel, Machine: "main", Key: PublicLine(key(t).PublicKey())}, laptop)

	s := n.state(t)
	if len(s.Devices) != 3 || s.Next != 3 {
		t.Fatalf("devices %d, next %d", len(s.Devices), s.Next)
	}
	if d, ok := s.Find(ssh.FingerprintSHA256(laptop.PublicKey())); !ok || d.Name != "laptop" || d.Since != 1 {
		t.Fatalf("laptop: %+v %v", d, ok)
	}
}

func TestAnEntryNobodyTrustedSignedIsRefused(t *testing.T) {
	n := newNetwork(t)
	stranger := key(t)
	e := Entry{Seq: 1, Prev: n.anchor, Time: at, Op: OpAdd, Device: principal("stranger", stranger)}
	if err := e.Sign(stranger); err != nil {
		t.Fatal(err)
	}
	if err := n.state(t).Check(e); err == nil || !strings.Contains(err.Error(), "neither a trusted principal nor the recovery key") {
		t.Fatalf("a self-signed add was taken: %v", err)
	}
}

func TestASentinelCannotSignTheLog(t *testing.T) {
	n := newNetwork(t)
	sentinel := key(t)
	n.write(t, OpAdd, &Device{Name: "main-sentinel", Role: auth.Sentinel, Machine: "main", Key: PublicLine(sentinel.PublicKey())}, n.alice)
	_, err := n.state(t).Write(OpAdd, principal("evil", key(t)), "", sentinel, at)
	if err == nil || !strings.Contains(err.Error(), "only a principal signs the log") {
		t.Fatalf("a sentinel signed an add: %v", err)
	}
}

func TestAChangedEntryNoLongerVerifies(t *testing.T) {
	n := newNetwork(t)
	n.write(t, OpAdd, &Device{Name: "main-sentinel", Role: auth.Sentinel, Machine: "main", Key: PublicLine(key(t).PublicKey())}, n.alice)
	n.log[1].Device.Role = auth.Principal
	if _, err := Replay(n.anchor, n.log); err == nil || !errors.Is(err, auth.ErrBadSignature) {
		t.Fatalf("a sentinel turned principal still replays: %v", err)
	}
}

func TestAnotherGenesisIsNotThisNetwork(t *testing.T) {
	n := newNetwork(t)
	other := newNetwork(t)
	if _, err := Replay(n.anchor, other.log); !errors.Is(err, ErrAnchor) {
		t.Fatalf("a log with another anchor replays: %v", err)
	}
	forged := n.log[0]
	forged.Device = principal("mallory", key(t))
	if _, err := Replay(n.anchor, []Entry{forged}); !errors.Is(err, ErrAnchor) {
		t.Fatalf("a changed genesis replays: %v", err)
	}
}

func TestAGenesisNeedsTheRecoveryKeysSignature(t *testing.T) {
	mallory := key(t)
	e := Entry{Time: at, Op: OpGenesis, Device: principal("mallory", mallory), Recovery: PublicLine(key(t).PublicKey())}
	if err := e.Sign(mallory); err != nil {
		t.Fatal(err)
	}
	anchor, _ := e.Hash()
	if _, err := Replay(anchor, []Entry{e}); err == nil || !strings.Contains(err.Error(), "recovery key's signature") {
		t.Fatalf("a genesis without the recovery key's signature replays: %v", err)
	}
}

func TestAnEntryMustExtendTheHead(t *testing.T) {
	n := newNetwork(t)
	stale := n.state(t)
	n.write(t, OpAdd, principal("laptop", key(t)), n.alice)
	e, err := stale.Write(OpAdd, principal("phone", key(t)), "", n.alice, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.state(t).Check(e); !errors.Is(err, ErrConflict) {
		t.Fatalf("an entry on an old head was taken: %v", err)
	}
	replayed := n.log[1]
	if err := n.state(t).Check(replayed); !errors.Is(err, ErrConflict) {
		t.Fatalf("an entry played twice was taken: %v", err)
	}
}

func TestTheLastPrincipalStays(t *testing.T) {
	n := newNetwork(t)
	_, err := n.state(t).Write(OpRemove, &Device{Name: "alice"}, "", n.alice, at)
	if err == nil || !strings.Contains(err.Error(), "last principal") {
		t.Fatalf("the last principal was removed: %v", err)
	}
	laptop := key(t)
	n.write(t, OpAdd, principal("laptop", laptop), n.alice)
	n.write(t, OpRemove, &Device{Name: "alice"}, n.alice)
	if _, err := n.state(t).Write(OpAdd, principal("phone", key(t)), "", n.alice, at); err == nil {
		t.Fatal("a removed principal still signs")
	}
}

func TestOnePrincipalCannotRemoveAnother(t *testing.T) {
	n := newNetwork(t)
	stolen := key(t)
	n.write(t, OpAdd, principal("laptop", stolen), n.alice)
	_, err := n.state(t).Write(OpRemove, &Device{Name: "alice"}, "", stolen, at)
	if err == nil || !strings.Contains(err.Error(), "removed by itself or by the recovery key") {
		t.Fatalf("a principal removed another: %v", err)
	}
	n.write(t, OpRemove, &Device{Name: "laptop"}, n.recovery)
	sentinel := &Device{Name: "main-sentinel", Role: auth.Sentinel, Machine: "main", Key: PublicLine(key(t).PublicKey())}
	n.write(t, OpAdd, sentinel, n.alice)
	n.write(t, OpRemove, &Device{Name: "main-sentinel"}, n.alice)
}

func TestNamesAndKeysAreNotReused(t *testing.T) {
	n := newNetwork(t)
	if _, err := n.state(t).Write(OpAdd, principal("alice", key(t)), "", n.alice, at); err == nil {
		t.Fatal("a second alice was added")
	}
	if _, err := n.state(t).Write(OpAdd, principal("laptop", n.alice), "", n.alice, at); err == nil {
		t.Fatal("alice's key was added again under another name")
	}
	if _, err := n.state(t).Write(OpAdd, principal("vault", n.recovery), "", n.alice, at); err == nil {
		t.Fatal("the recovery key was added as a device")
	}
}

func TestTheRegistryTakesEd25519KeysOnly(t *testing.T) {
	n := newNetwork(t)
	rsa := "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQDIvRYpTRvYk/LHuAhR1gXzKl9SsPzFn9NMvQ/vmQ0SkYqj4NIbyLW1kLx8c1a8WMMWg5GKPKdWxJEo5JL0ZPy0zGFMNbJePdnXT1YX7sKbW+7QjF5kbB5aYU7MZQZo+Pmh/GSuGlNj2DiH0fPo8ZrxSeO4J7s9N5lKrJK1y1dxmw=="
	if _, err := n.state(t).Write(OpAdd, &Device{Name: "old", Role: auth.Principal, Key: rsa}, "", n.alice, at); err == nil || !strings.Contains(err.Error(), "ed25519") {
		t.Fatalf("an RSA key was added: %v", err)
	}
}

func TestTheRecoveryKeyAdmitsAPrincipalWhenEveryDeviceIsLost(t *testing.T) {
	n := newNetwork(t)
	recovered, err := ParseRecovery(n.line)
	if err != nil {
		t.Fatal(err)
	}
	newMac := key(t)
	n.write(t, OpAdd, principal("new-mac", newMac), recovered)
	n.write(t, OpRemove, &Device{Name: "alice"}, recovered)
	if _, ok := n.state(t).Named("new-mac"); !ok {
		t.Fatal("new-mac is not trusted")
	}
}

func TestOnlyTheRecoveryKeyRotatesItself(t *testing.T) {
	n := newNetwork(t)
	next, _, err := NewRecovery()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.state(t).Write(OpRotateRecovery, nil, PublicLine(next.PublicKey()), n.alice, at); err == nil {
		t.Fatal("a principal rotated the recovery key")
	}
	e, err := n.state(t).Write(OpRotateRecovery, nil, PublicLine(next.PublicKey()), n.recovery, at)
	if err != nil {
		t.Fatal(err)
	}
	n.log = append(n.log, e)
	if _, err := n.state(t).Write(OpAdd, principal("phone", key(t)), "", n.recovery, at); err == nil {
		t.Fatal("the old recovery key still signs")
	}
	n.write(t, OpAdd, principal("phone", key(t)), next)
}

func TestARecoveryLineCopiedWrongIsRefused(t *testing.T) {
	_, line, err := NewRecovery()
	if err != nil {
		t.Fatal(err)
	}
	last := line[len(line)-1]
	swapped := byte('A')
	if last == 'A' {
		swapped = 'B'
	}
	for _, bad := range []string{line[:len(line)-1] + string(swapped), "devmachine-recovery-1:short", "ssh-ed25519 AAAA"} {
		if _, err := ParseRecovery(bad); !errors.Is(err, ErrRecoveryLine) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
}

func TestAHubThatDropsAnEntryIsRewritingHistory(t *testing.T) {
	n := newNetwork(t)
	n.write(t, OpAdd, principal("laptop", key(t)), n.alice)
	seen := append([]Entry(nil), n.log...)
	n.write(t, OpAdd, principal("phone", key(t)), n.alice)
	if ok, err := Extends(seen, n.log); err != nil || !ok {
		t.Fatalf("a longer log does not extend: %v %v", ok, err)
	}
	if ok, _ := Extends(seen, n.log[:1]); ok {
		t.Fatal("a log missing an entry extends what was seen")
	}
}

func TestTwoWritersAtOnceSettleOnTheSameLogEverywhere(t *testing.T) {
	n := newNetwork(t)
	bob := key(t)
	n.write(t, OpAdd, principal("bob", bob), n.alice)
	base := n.state(t)
	fromAlice, err := base.Write(OpAdd, principal("laptop", key(t)), "", n.alice, at)
	if err != nil {
		t.Fatal(err)
	}
	fromBob, err := base.Write(OpAdd, principal("phone", key(t)), "", bob, at)
	if err != nil {
		t.Fatal(err)
	}
	hubA := append(append([]Entry(nil), n.log...), fromAlice)
	hubB := append(append([]Entry(nil), n.log...), fromBob)

	ab, orphansAB, err := Merge(n.anchor, hubA, hubB)
	if err != nil {
		t.Fatal(err)
	}
	ba, orphansBA, err := Merge(n.anchor, hubB, hubA)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := Extends(ab, ba); !ok || len(ab) != len(ba) {
		t.Fatal("the two hubs settled on different logs")
	}
	if len(orphansAB) != 1 || len(orphansBA) != 1 {
		t.Fatalf("orphans: %d and %d", len(orphansAB), len(orphansBA))
	}
	ha, _ := orphansAB[0].Hash()
	hb, _ := orphansBA[0].Hash()
	if ha != hb {
		t.Fatal("the hubs orphaned different entries")
	}
}

func TestMergeRefusesALogFromAnotherAnchor(t *testing.T) {
	n := newNetwork(t)
	other := newNetwork(t)
	if _, _, err := Merge(n.anchor, n.log, other.log); !errors.Is(err, ErrAnchor) {
		t.Fatalf("merged a foreign log: %v", err)
	}
}

func TestTheSignatureCoversEveryFieldAndOnlyThisContext(t *testing.T) {
	n := newNetwork(t)
	e := n.write(t, OpAdd, principal("laptop", key(t)), n.alice)
	data, err := e.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), signingContext) {
		t.Fatal("no signing context")
	}
	var fields map[string]any
	if err := json.Unmarshal(data[len(signingContext):], &fields); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"seq", "prev", "time", "op", "device", "by"} {
		if _, ok := fields[f]; !ok {
			t.Fatalf("the signature does not cover %s", f)
		}
	}
	if _, ok := fields["sig"]; ok {
		t.Fatal("the signature covers itself")
	}
	moved := e
	moved.Time = moved.Time.Add(time.Hour)
	before, _ := Replay(n.anchor, n.log[:1])
	if err := before.Check(moved); !errors.Is(err, auth.ErrBadSignature) {
		t.Fatalf("a changed time still verifies: %v", err)
	}
}

func TestCanonicalBytesDoNotDependOnFieldOrder(t *testing.T) {
	a, err := canonical(map[string]any{"b": 1, "a": "x"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := canonical(struct {
		A string `json:"a"`
		B int    `json:"b"`
	}{"x", 1})
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != `{"a":"x","b":1}` || string(a) != string(b) {
		t.Fatalf("%s vs %s", a, b)
	}
}

func TestARemovalIsNeverTheEntryAForkDrops(t *testing.T) {
	n := newNetwork(t)
	mallory := key(t)
	n.write(t, OpAdd, principal("mallory", mallory), n.alice)
	base := n.state(t)
	removal, err := base.Write(OpRemove, &Device{Name: "mallory"}, "", n.recovery, at)
	if err != nil {
		t.Fatal(err)
	}
	removalHash, _ := removal.Hash()
	var race Entry
	for i := 0; ; i++ {
		race, err = base.Write(OpAdd, principal("mallory-2", key(t)), "", mallory, at.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if h, _ := race.Hash(); h < removalHash {
			break
		}
	}
	withRemoval := append(append([]Entry(nil), n.log...), removal)
	withRace := append(append([]Entry(nil), n.log...), race)
	for _, order := range [][2][]Entry{{withRemoval, withRace}, {withRace, withRemoval}} {
		merged, orphans, err := Merge(n.anchor, order[0], order[1])
		if err != nil {
			t.Fatal(err)
		}
		if last := merged[len(merged)-1]; last.Op != OpRemove || len(orphans) != 1 || orphans[0].Op != OpAdd {
			t.Fatalf("the removal lost to a smaller hash: kept %s", last.Op)
		}
	}
}

func TestAForkWhereBothSidesRevokeIsNotSettledOnItsOwn(t *testing.T) {
	n := newNetwork(t)
	for _, name := range []string{"one", "two"} {
		n.write(t, OpAdd, &Device{Name: name, Role: auth.Sentinel, Machine: name, Key: PublicLine(key(t).PublicKey())}, n.alice)
	}
	base := n.state(t)
	a, _ := base.Write(OpRemove, &Device{Name: "one"}, "", n.alice, at)
	b, _ := base.Write(OpRemove, &Device{Name: "two"}, "", n.alice, at)
	_, _, err := Merge(n.anchor, append(append([]Entry(nil), n.log...), a), append(append([]Entry(nil), n.log...), b))
	if !errors.Is(err, ErrFork) {
		t.Fatalf("a fork of two removals was settled on its own: %v", err)
	}
}

func TestASignatureWrittenAnotherWayIsRefused(t *testing.T) {
	n := newNetwork(t)
	e := n.write(t, OpAdd, principal("laptop", key(t)), n.alice)
	raw, err := base64.StdEncoding.DecodeString(e.Sig)
	if err != nil {
		t.Fatal(err)
	}
	var sig ssh.Signature
	if err := ssh.Unmarshal(raw, &sig); err != nil {
		t.Fatal(err)
	}
	sig.Rest = []byte{0}
	padded := e
	padded.Sig = base64.StdEncoding.EncodeToString(append(ssh.Marshal(&sig), 0))
	before, _ := Replay(n.anchor, n.log[:1])
	if err := before.Check(padded); !errors.Is(err, auth.ErrBadSignature) {
		t.Fatalf("a re-encoded signature verifies: %v", err)
	}
	trailing := e
	trailing.Sig = base64.RawStdEncoding.EncodeToString(raw)
	if trailing.Sig != e.Sig {
		if err := before.Check(trailing); !errors.Is(err, auth.ErrBadSignature) {
			t.Fatalf("unpadded base64 verifies: %v", err)
		}
	}
}

func TestAnEntryCarriesOnlyTheFieldsItsOperationUses(t *testing.T) {
	n := newNetwork(t)
	next, _, _ := NewRecovery()
	cases := []struct {
		op       Op
		device   *Device
		recovery string
	}{
		{OpAdd, principal("laptop", key(t)), PublicLine(next.PublicKey())},
		{OpRotateRecovery, principal("laptop", key(t)), PublicLine(next.PublicKey())},
		{OpRemove, &Device{Name: "alice", Role: auth.Sentinel}, ""},
	}
	for _, c := range cases {
		e := Entry{Seq: 1, Prev: n.anchor, Time: at, Op: c.op, Device: c.device, Recovery: c.recovery}
		if err := e.Sign(n.recovery); err != nil {
			t.Fatal(err)
		}
		if err := n.state(t).Check(e); err == nil {
			t.Fatalf("%s with fields it does not use was taken", c.op)
		}
	}
}

func TestEveryRecoveryKeyEntryIsRecordedAndAStoreTellsOfNewOnes(t *testing.T) {
	alice := key(t)
	recovery, _, err := NewRecovery()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	g, anchor, err := Genesis(Device{Name: "alice", Role: auth.Principal, Key: PublicLine(alice.PublicKey())}, alice, recovery, at)
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(t.TempDir(), anchor)
	if err != nil {
		t.Fatal(err)
	}
	var told []RecoveryUse
	store.OnRecovery(func(u RecoveryUse) { told = append(told, u) })
	if err := store.Append(g); err != nil {
		t.Fatal(err)
	}
	st, _ := store.State()
	bob := key(t)
	byAlice, err := st.Write(OpAdd, &Device{Name: "bob", Role: auth.Principal, Key: PublicLine(bob.PublicKey())}, "", alice, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(byAlice); err != nil {
		t.Fatal(err)
	}
	st, _ = store.State()
	byRecovery, err := st.Write(OpRemove, &Device{Name: "bob"}, "", recovery, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(byRecovery); err != nil {
		t.Fatal(err)
	}
	st, _ = store.State()
	want := []RecoveryUse{{Seq: 2, Time: at.Add(time.Minute), Op: OpRemove, Device: "bob"}}
	if !reflect.DeepEqual(st.RecoveryUses, want) {
		t.Fatalf("recorded %+v", st.RecoveryUses)
	}
	if !reflect.DeepEqual(told, want) {
		t.Fatalf("told %+v; the genesis and alice's entry are not the recovery key's own use", told)
	}

	// Another copy that adopts the log hears of it once.
	other, err := Open(t.TempDir(), anchor)
	if err != nil {
		t.Fatal(err)
	}
	var heard []RecoveryUse
	other.OnRecovery(func(u RecoveryUse) { heard = append(heard, u) })
	if _, err := other.Adopt(store.Log()); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Adopt(store.Log()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(heard, want) {
		t.Fatalf("an adopted log told %+v", heard)
	}
}

func TestABranchThatCarriesTheOthersRevocationsSettlesAForkWhereBothRevoke(t *testing.T) {
	n := newNetwork(t)
	for _, name := range []string{"one", "two"} {
		n.write(t, OpAdd, &Device{Name: name, Role: auth.Sentinel, Machine: name, Key: PublicLine(key(t).PublicKey())}, n.alice)
	}
	base := n.state(t)
	a, _ := base.Write(OpRemove, &Device{Name: "one"}, "", n.alice, at)
	b, _ := base.Write(OpRemove, &Device{Name: "two"}, "", n.alice, at)
	branchA := append(append([]Entry(nil), n.log...), a)
	branchB := append(append([]Entry(nil), n.log...), b)
	// The resolution: branch A also removes two.
	sa, err := Replay(n.anchor, branchA)
	if err != nil {
		t.Fatal(err)
	}
	carry, err := sa.Write(OpRemove, &Device{Name: "two"}, "", n.alice, at)
	if err != nil {
		t.Fatal(err)
	}
	resolved := append(branchA, carry)
	for _, order := range [][2][]Entry{{resolved, branchB}, {branchB, resolved}} {
		merged, orphans, err := Merge(n.anchor, order[0], order[1])
		if err != nil {
			t.Fatalf("the resolved branch did not settle the fork: %v", err)
		}
		if len(merged) != len(resolved) || len(orphans) != 1 {
			t.Fatalf("kept %d entries and %d orphans", len(merged), len(orphans))
		}
	}
}

func TestAStolenPrincipalsBranchNeverOutrunsTheRecoveryKeysRemovalOfIt(t *testing.T) {
	n := newNetwork(t)
	mallory := key(t)
	n.write(t, OpAdd, principal("mallory", mallory), n.alice)
	n.write(t, OpAdd, &Device{Name: "box", Role: auth.Sentinel, Machine: "box", Key: PublicLine(key(t).PublicKey())}, n.alice)
	base := n.state(t)
	removal, _ := base.Write(OpRemove, &Device{Name: "mallory"}, "", n.recovery, at)
	honest := append(append([]Entry(nil), n.log...), removal)
	// Mallory removes a sentinel, so her branch revokes too, and adds a
	// device of her own on top.
	theirs := append([]Entry(nil), n.log...)
	st := base
	for _, w := range []struct {
		op Op
		d  *Device
	}{{OpRemove, &Device{Name: "box"}}, {OpAdd, principal("evil", key(t))}} {
		e, err := st.Write(w.op, w.d, "", mallory, at)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Apply(e); err != nil {
			t.Fatal(err)
		}
		theirs = append(theirs, e)
	}
	if _, _, err := Merge(n.anchor, theirs, honest); !errors.Is(err, ErrFork) {
		t.Fatalf("the stolen principal's branch was not refused: %v", err)
	}
	// Carrying the removal of box onto the honest branch settles it there.
	hs, _ := Replay(n.anchor, honest)
	carry, err := hs.Write(OpRemove, &Device{Name: "box"}, "", n.alice, at)
	if err != nil {
		t.Fatal(err)
	}
	merged, _, err := Merge(n.anchor, theirs, append(honest, carry))
	if err != nil {
		t.Fatal(err)
	}
	if end, _ := Replay(n.anchor, merged); func() bool { _, ok := end.Named("mallory"); _, evil := end.Named("evil"); return ok || evil }() {
		t.Fatal("the stolen principal or its device is trusted after the fork settled")
	}
}

func TestAStolenPrincipalThatRemovesItselfNeverKeepsTheDeviceItAdded(t *testing.T) {
	n := newNetwork(t)
	mallory := key(t)
	n.write(t, OpAdd, principal("mallory", mallory), n.alice)
	base := n.state(t)
	removal, _ := base.Write(OpRemove, &Device{Name: "mallory"}, "", n.recovery, at)
	honest := append(append([]Entry(nil), n.log...), removal)
	removalHash, _ := removal.Hash()
	// Mallory adds a device of her own, grinding its time until her branch
	// has the smaller hash, then removes herself so both branches remove
	// exactly her.
	var theirs []Entry
	for i := 0; ; i++ {
		st := base
		add, err := st.Write(OpAdd, principal("evil", key(t)), "", mallory, at.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if h, _ := add.Hash(); h >= removalHash {
			continue
		}
		if err := st.Apply(add); err != nil {
			t.Fatal(err)
		}
		self, err := st.Write(OpRemove, &Device{Name: "mallory"}, "", mallory, at)
		if err != nil {
			t.Fatal(err)
		}
		theirs = append(append(append([]Entry(nil), n.log...), add), self)
		break
	}
	for _, order := range [][2][]Entry{{theirs, honest}, {honest, theirs}} {
		merged, _, err := Merge(n.anchor, order[0], order[1])
		if err != nil {
			t.Fatal(err)
		}
		end, _ := Replay(n.anchor, merged)
		if _, ok := end.Named("evil"); ok {
			t.Fatal("the stolen principal's device outlived the recovery key's removal of it")
		}
	}
}
