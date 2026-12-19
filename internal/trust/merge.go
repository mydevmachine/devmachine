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
// the recovery key wins over one that does not, and two such branches are
// refused with ErrFork; otherwise the branch whose first differing entry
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
		return nil, nil, fmt.Errorf("%w (from entry %d)", ErrFork, common)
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
