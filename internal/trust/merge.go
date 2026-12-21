package trust

import "fmt"

// Extends says whether log keeps every entry of seen, in order, as its
// start. A device keeps the log it last verified; a hub whose log does not
// extend it has rewritten history.
func Extends(seen, log []Entry) (bool, error) {
	if len(log) < len(seen) {
		return false, nil
	}
	for i := range seen {
		a, err := seen[i].Hash()
		if err != nil {
			return false, err
		}
		b, err := log[i].Hash()
		if err != nil {
			return false, err
		}
		if a != b {
			return false, nil
		}
	}
	return true, nil
}

// Merge combines a log with one from another hub. Both are verified from
// the anchor. Where they part, a branch that removes a device or rotates
// the recovery key wins over one that does not. When both do, a branch that
// carries every revocation of the other, so nothing the other revoked is
// trusted in it and it ends on the same recovery key, wins; that is what
// `devmachine auth registry resolve` signs. Two that do not are refused
// with ErrFork. Otherwise the branch whose first differing entry
// has the smaller hash wins, so every hub that sees both picks the same
// one. The other branch's entries come back as orphans, for their writers
// to sign again on the new head.
func Merge(anchor string, mine, theirs []Entry) (merged, orphans []Entry, err error) {
	if _, err := Replay(anchor, mine); err != nil {
		return nil, nil, fmt.Errorf("this log: %w", err)
	}
	if _, err := Replay(anchor, theirs); err != nil {
		return nil, nil, fmt.Errorf("the other log: %w", err)
	}
	common := 0
	for common < len(mine) && common < len(theirs) {
		a, err := mine[common].Hash()
		if err != nil {
			return nil, nil, err
		}
		b, err := theirs[common].Hash()
		if err != nil {
			return nil, nil, err
		}
		if a != b {
			break
		}
		common++
	}
	switch {
	case common == len(theirs):
		return mine, nil, nil
	case common == len(mine):
		return theirs, nil, nil
	}
	// A removal or a recovery rotation is never the one dropped: whoever
	// writes the other branch can choose its hash by trying times, and would
	// otherwise always outrun the entry that revokes them.
	mineRevokes, theirsRevokes := revokes(mine[common:]), revokes(theirs[common:])
	switch {
	case mineRevokes && theirsRevokes:
		mineCovers, err := Covers(anchor, mine, theirs, common)
		if err != nil {
			return nil, nil, err
		}
		theirsCovers, err := Covers(anchor, theirs, mine, common)
		if err != nil {
			return nil, nil, err
		}
		switch {
		case mineCovers && !theirsCovers:
			return mine, append([]Entry(nil), theirs[common:]...), nil
		case theirsCovers && !mineCovers:
			return theirs, append([]Entry(nil), mine[common:]...), nil
		case !mineCovers && !theirsCovers:
			return nil, nil, fmt.Errorf("%w (from entry %d)", ErrFork, common)
		}
	case mineRevokes:
		return mine, append([]Entry(nil), theirs[common:]...), nil
	case theirsRevokes:
		return theirs, append([]Entry(nil), mine[common:]...), nil
	}
	a, _ := mine[common].Hash()
	b, _ := theirs[common].Hash()
	if a < b {
		return mine, append([]Entry(nil), theirs[common:]...), nil
	}
	return theirs, append([]Entry(nil), mine[common:]...), nil
}

func revokes(branch []Entry) bool {
	for _, e := range branch {
		if e.Op == OpRemove || e.Op == OpRotateRecovery {
			return true
		}
	}
	return false
}

// Covers says whether the branch of log keeps every revocation the branch
// of other makes from entry from on: no device other removes is trusted at
// the end of log, by key, or signed any of log's entries from entry from on,
// and if other rotates the recovery key, log ends on the key other ends on. Both logs must be valid from the anchor.
func Covers(anchor string, log, other []Entry, from int) (bool, error) {
	revoked, rotated, otherEnd, err := Revocations(anchor, other, from)
	if err != nil {
		return false, err
	}
	end, err := Replay(anchor, log)
	if err != nil {
		return false, err
	}
	for _, d := range revoked {
		if _, ok := end.Find(d.Fingerprint); ok {
			return false, nil
		}
		// An entry signed by a device the other branch revoked never
		// counts: a stolen key that removes itself after adding a device
		// of its own must not tie with the removal of it.
		for _, e := range log {
			if e.Seq >= from && e.By == d.Fingerprint {
				return false, nil
			}
		}
	}
	if rotated && end.Recovery != otherEnd.Recovery {
		return false, nil
	}
	return true, nil
}

// Revocations replays log and returns, from entry from on, each device it
// removes, as it was trusted just before, whether it rotates the recovery key, and the
// state it ends in.
func Revocations(anchor string, log []Entry, from int) (removed []Trusted, rotated bool, end State, err error) {
	if len(log) == 0 {
		return nil, false, State{}, fmt.Errorf("%w: the log is empty", ErrAnchor)
	}
	s, err := genesis(anchor, log[0])
	if err != nil {
		return nil, false, State{}, err
	}
	for _, e := range log[1:] {
		if e.Seq >= from {
			switch e.Op {
			case OpRemove:
				if e.Device != nil {
					if d, ok := s.Named(e.Device.Name); ok {
						removed = append(removed, d)
					}
				}
			case OpRotateRecovery:
				rotated = true
			}
		}
		if err := s.Apply(e); err != nil {
			return nil, false, State{}, err
		}
	}
	return removed, rotated, s, nil
}
