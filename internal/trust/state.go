package trust

import (
	"fmt"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
)

// Trusted is a device the log trusts, with the key parsed.
type Trusted struct {
	Device
	Fingerprint string
	Since       int
	// Added is the signed time of the entry that added the device.
	Added  time.Time
	public ssh.PublicKey
}

// State is what replaying a log gives: who is trusted, the recovery key in
// force, and the head the next entry must extend.
type State struct {
	Anchor   string
	Head     string
	Next     int
	Recovery string
	Devices  []Trusted
	// RecoveryUses are the entries after the genesis the recovery key
	// signed, oldest first: its use is shown wherever trust is, so it cannot
	// go unnoticed.
	RecoveryUses []RecoveryUse

	recoveryKey ssh.PublicKey
}

// Replay verifies a whole log from the anchor and returns its state. The
// first entry must hash to anchor; every later one must be valid where it
// stands.
func Replay(anchor string, log []Entry) (State, error) {
	if len(log) == 0 {
		return State{}, fmt.Errorf("%w: the log is empty", ErrAnchor)
	}
	s, err := genesis(anchor, log[0])
	if err != nil {
		return State{}, err
	}
	for _, e := range log[1:] {
		if err := s.Apply(e); err != nil {
			return State{}, err
		}
	}
	return s, nil
}

func genesis(anchor string, e Entry) (State, error) {
	hash, err := e.Hash()
	if err != nil {
		return State{}, err
	}
	if hash != anchor {
		return State{}, fmt.Errorf("%w: entry 0 hashes to %s", ErrAnchor, hash)
	}
	if e.Op != OpGenesis || e.Seq != 0 || e.Prev != "" || e.Device == nil || e.Device.Role != auth.Principal {
		return State{}, fmt.Errorf("%w: entry 0 is not a genesis naming a principal", ErrAnchor)
	}
	s := State{Anchor: anchor}
	first, err := trusted(*e.Device, 0)
	if err != nil {
		return State{}, err
	}
	if e.By != first.Fingerprint {
		return State{}, fmt.Errorf("entry 0 must be signed by its own principal")
	}
	if err := verify(first.public, e, e.Sig); err != nil {
		return State{}, fmt.Errorf("entry 0: the principal's signature: %w", err)
	}
	recovery, err := parseKey(e.Recovery)
	if err != nil {
		return State{}, fmt.Errorf("entry 0: the recovery key is %w", err)
	}
	if err := verify(recovery, e, e.RecoverySig); err != nil {
		return State{}, fmt.Errorf("entry 0: the recovery key's signature: %w", err)
	}
	s.Devices = []Trusted{first}
	s.Recovery, s.recoveryKey = e.Recovery, recovery
	s.Head, s.Next = anchor, 1
	return s, nil
}

func trusted(d Device, seq int) (Trusted, error) {
	if !validName.MatchString(d.Name) {
		return Trusted{}, fmt.Errorf("%q is not a device name", d.Name)
	}
	if d.Role != auth.Principal && d.Role != auth.Sentinel {
		return Trusted{}, fmt.Errorf("%q is not a role", d.Role)
	}
	if d.Role == auth.Sentinel && d.Machine == "" {
		return Trusted{}, fmt.Errorf("the sentinel %s names no machine", d.Name)
	}
	if d.Workspace != "" && (d.Role != auth.Sentinel || d.Machine == d.Name || !validName.MatchString(d.Workspace)) {
		return Trusted{}, fmt.Errorf("%s cannot answer for the workspace %q", d.Name, d.Workspace)
	}
	pub, err := parseKey(d.Key)
	if err != nil {
		return Trusted{}, fmt.Errorf("the key of %s is %w", d.Name, err)
	}
	return Trusted{Device: d, Fingerprint: ssh.FingerprintSHA256(pub), Since: seq, public: pub}, nil
}

// Named returns the trusted device with this name.
func (s State) Named(name string) (Trusted, bool) {
	for _, d := range s.Devices {
		if d.Name == name {
			return d, true
		}
	}
	return Trusted{}, false
}

// Find returns the trusted device whose key has this fingerprint.
func (s State) Find(fingerprint string) (Trusted, bool) {
	for _, d := range s.Devices {
		if d.Fingerprint == fingerprint {
			return d, true
		}
	}
	return Trusted{}, false
}

// Check says whether e is valid as the next entry, without applying it.
func (s State) Check(e Entry) error {
	_, err := s.next(e)
	return err
}

// Apply checks e and makes it part of the state.
func (s *State) Apply(e Entry) error {
	next, err := s.next(e)
	if err != nil {
		return err
	}
	*s = next
	return nil
}

// RecoveryUse is one entry the recovery key signed.
type RecoveryUse struct {
	Seq    int       `json:"seq"`
	Time   time.Time `json:"time"`
	Op     Op        `json:"op"`
	Device string    `json:"device,omitempty"`
}

func (s State) next(e Entry) (State, error) {
	if e.Seq != s.Next || e.Prev != s.Head {
		return State{}, fmt.Errorf("%w: entry %d follows %s, the head is %d at %s", ErrConflict, e.Seq, short(e.Prev), s.Next-1, short(s.Head))
	}
	signer, byRecovery, err := s.signer(e.By)
	if err != nil {
		return State{}, fmt.Errorf("entry %d: %w", e.Seq, err)
	}
	if err := verify(signer, e, e.Sig); err != nil {
		return State{}, fmt.Errorf("entry %d: %w", e.Seq, err)
	}
	if e.RecoverySig != "" {
		return State{}, fmt.Errorf("entry %d: only entry 0 carries a second signature", e.Seq)
	}
	if e.Recovery != "" && e.Op != OpRotateRecovery {
		return State{}, fmt.Errorf("entry %d: only rotate-recovery names a recovery key", e.Seq)
	}
	if e.Device != nil && e.Op != OpAdd && e.Op != OpRemove {
		return State{}, fmt.Errorf("entry %d: %s names no device", e.Seq, e.Op)
	}
	n := s
	n.Devices = append([]Trusted(nil), s.Devices...)
	if byRecovery {
		use := RecoveryUse{Seq: e.Seq, Time: e.Time, Op: e.Op}
		if e.Device != nil {
			use.Device = e.Device.Name
		}
		n.RecoveryUses = append(append([]RecoveryUse(nil), s.RecoveryUses...), use)
	}
	switch e.Op {
	case OpAdd:
		if e.Device == nil {
			return State{}, fmt.Errorf("entry %d adds no device", e.Seq)
		}
		d, err := trusted(*e.Device, e.Seq)
		if err != nil {
			return State{}, fmt.Errorf("entry %d: %w", e.Seq, err)
		}
		d.Added = e.Time
		if _, taken := s.Named(d.Name); taken {
			return State{}, fmt.Errorf("entry %d: a device named %s is already trusted", e.Seq, d.Name)
		}
		if other, taken := s.Find(d.Fingerprint); taken {
			return State{}, fmt.Errorf("entry %d: the key is already trusted as %s", e.Seq, other.Name)
		}
		if d.Fingerprint == ssh.FingerprintSHA256(s.recoveryKey) {
			return State{}, fmt.Errorf("entry %d: the recovery key cannot be a device", e.Seq)
		}
		if d.Workspace != "" {
			for _, other := range s.Devices {
				if other.Workspace == d.Workspace && other.Machine == d.Machine {
					return State{}, fmt.Errorf("entry %d: %s already answers for the workspace %s on %s", e.Seq, other.Name, d.Workspace, d.Machine)
				}
			}
		}
		n.Devices = append(n.Devices, d)
	case OpRemove:
		if e.Device == nil {
			return State{}, fmt.Errorf("entry %d removes no device", e.Seq)
		}
		if e.Device.Role != "" || e.Device.Key != "" || e.Device.Machine != "" || e.Device.Workspace != "" {
			return State{}, fmt.Errorf("entry %d: a removal names the device only", e.Seq)
		}
		gone, ok := s.Named(e.Device.Name)
		if !ok {
			return State{}, fmt.Errorf("entry %d: no device named %s is trusted", e.Seq, e.Device.Name)
		}
		if gone.Role == auth.Principal && s.principals() == 1 {
			return State{}, fmt.Errorf("entry %d: %s is the last principal", e.Seq, gone.Name)
		}
		// One stolen principal key must not be able to remove every other
		// principal: a principal leaves by its own hand or the recovery key's.
		if gone.Role == auth.Principal && !byRecovery && e.By != gone.Fingerprint {
			return State{}, fmt.Errorf("entry %d: a principal is removed by itself or by the recovery key, not by %s", e.Seq, e.By)
		}
		kept := n.Devices[:0]
		for _, d := range n.Devices {
			if d.Name != gone.Name {
				kept = append(kept, d)
			}
		}
		n.Devices = kept
	case OpRotateRecovery:
		if !byRecovery {
			return State{}, fmt.Errorf("entry %d: only the recovery key rotates itself", e.Seq)
		}
		recovery, err := parseKey(e.Recovery)
		if err != nil {
			return State{}, fmt.Errorf("entry %d: the new recovery key is %w", e.Seq, err)
		}
		if _, taken := s.Find(ssh.FingerprintSHA256(recovery)); taken {
			return State{}, fmt.Errorf("entry %d: the new recovery key is a device's key", e.Seq)
		}
		n.Recovery, n.recoveryKey = e.Recovery, recovery
	default:
		return State{}, fmt.Errorf("entry %d: %q is not an operation the log takes", e.Seq, e.Op)
	}
	hash, err := e.Hash()
	if err != nil {
		return State{}, err
	}
	n.Head, n.Next = hash, e.Seq+1
	return n, nil
}

// signer is the key that may sign an entry: a trusted principal's, or the
// recovery key in force.
func (s State) signer(by string) (ssh.PublicKey, bool, error) {
	if by == ssh.FingerprintSHA256(s.recoveryKey) {
		return s.recoveryKey, true, nil
	}
	d, ok := s.Find(by)
	if !ok {
		return nil, false, fmt.Errorf("signed by %s, which is neither a trusted principal nor the recovery key", by)
	}
	if d.Role != auth.Principal {
		return nil, false, fmt.Errorf("signed by %s, a %s: only a principal signs the log", d.Name, d.Role)
	}
	return d.public, false, nil
}

func (s State) principals() int {
	n := 0
	for _, d := range s.Devices {
		if d.Role == auth.Principal {
			n++
		}
	}
	return n
}

func short(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	if hash == "" {
		return "nothing"
	}
	return hash
}
