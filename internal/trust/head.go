package trust

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Head is an entry a log must hold: how many entries the log has up to and
// including it (one more than its seq), and its hash. A deploy pins
// the head the deploying device verified, so a hub or sentinel that starts
// with no entries cannot be handed a branch that forked before it.
type Head struct {
	Seq  int
	Hash string
}

var validHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ParseHead reads "count:hash".
func ParseHead(s string) (Head, error) {
	seq, hash, ok := strings.Cut(s, ":")
	n, err := strconv.Atoi(seq)
	if !ok || err != nil || n < 1 || !validHash.MatchString(hash) {
		return Head{}, fmt.Errorf("%q is not a head: it is the entry's number, a colon, and its hash", s)
	}
	return Head{Seq: n, Hash: hash}, nil
}

func (h Head) String() string { return strconv.Itoa(h.Seq) + ":" + h.Hash }

// HeadOf is the last entry of log; zero for an empty log.
func HeadOf(log []Entry) (Head, error) {
	if len(log) == 0 {
		return Head{}, nil
	}
	hash, err := log[len(log)-1].Hash()
	if err != nil {
		return Head{}, err
	}
	return Head{Seq: len(log), Hash: hash}, nil
}

// ErrNotPinned means a log does not hold the pinned head.
var ErrNotPinned = errors.New("the log does not hold the entry this node was deployed with")

// holds says log holds h; any log holds the zero head.
func (h Head) holds(log []Entry) bool {
	if h.Seq == 0 {
		return true
	}
	if len(log) < h.Seq {
		return false
	}
	got, err := log[h.Seq-1].Hash()
	return err == nil && got == h.Hash
}
