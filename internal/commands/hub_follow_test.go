package commands

import (
	"bytes"
	"strings"
	"testing"
)

func TestFollowingDropsWhatReachesPastTheScreen(t *testing.T) {
	var got bytes.Buffer
	w := &screenOnly{w: &got}
	in := "a\x1b[31mred\x1b[0m\x1b]52;c;c2VjcmV0\x07b\x1b]0;title\x1b\\c\x1bP+q\x1b\\d"
	// Split anywhere: a sequence can arrive in two writes.
	for _, part := range []string{in[:9], in[9:20], in[20:]} {
		if _, err := w.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	if want := "a\x1b[31mred\x1b[0mbcd"; got.String() != want {
		t.Fatalf("got %q, want %q", got.String(), want)
	}
}

func TestFollowEndsWithTheErrorTheStreamEndedWith(t *testing.T) {
	stream := "event: screen\ndata: {\"data\":\"aGk=\",\"width\":2,\"height\":1}\n\nevent: end\ndata: {\"error\":\"broke\"}\n\n"
	var out bytes.Buffer
	err := readFollow(strings.NewReader(stream), &out, false)
	if err == nil || !strings.Contains(err.Error(), "broke") || out.String() != "hi" {
		t.Fatalf("got %v and %q", err, out.String())
	}
}

func TestFollowingKeepsUTF8Whole(t *testing.T) {
	var got bytes.Buffer
	if _, err := (&screenOnly{w: &got}).Write([]byte("ok 😀 ő")); err != nil {
		t.Fatal(err)
	}
	if got.String() != "ok 😀 ő" {
		t.Fatalf("got %q", got.String())
	}
}
