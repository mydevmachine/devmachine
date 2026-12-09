package sessions

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestKeysPressesOnlyNamedKeys(t *testing.T) {
	c := &scriptClient{}
	ctx := context.Background()
	if err := Keys(ctx, c, "web", []string{"Escape", "C-c", "Enter"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.script, "tmux send-keys -t '=web': Escape C-c Enter") {
		t.Fatalf("script:\n%s", c.script)
	}
	c.script = ""
	for _, bad := range [][]string{nil, {"x"}, {"Enter;id"}, {"C-C"}, {"C-cc"}, {"-X"}, {"$(id)"}, {"Enter", "kill-server"}, make([]string, 33)} {
		if err := Keys(ctx, c, "web", bad); !errors.Is(err, ErrBadKey) {
			t.Fatalf("%q: got %v", bad, err)
		}
	}
	if err := Keys(ctx, c, "a b", []string{"Enter"}); !errors.Is(err, ErrBadName) {
		t.Fatalf("got %v", err)
	}
	if c.script != "" {
		t.Fatalf("a refused call still ran: %s", c.script)
	}
}

func TestAGatedKeyAsksForKeysAndRunByName(t *testing.T) {
	inner := &scriptClient{}
	c := Gated(inner)
	if err := Keys(context.Background(), c, "web", []string{"Escape", "C-c"}); err != nil {
		t.Fatal(err)
	}
	if inner.command != "devmachine-remote-gate 1 keys web Escape C-c" {
		t.Fatalf("keys: %q", inner.command)
	}
	inner.out = "hi\n\n@@EXIT@@ 0\n"
	got, err := Exec(context.Background(), c, "echo it's")
	if err != nil {
		t.Fatal(err)
	}
	if inner.command != "devmachine-remote-gate 1 run" || inner.script != "echo it's" {
		t.Fatalf("run: %q with %q", inner.command, inner.script)
	}
	if got.Output != "hi\n" || got.ExitCode != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestExecSendsTheCommandQuotedToTheLoginShell(t *testing.T) {
	c := &scriptClient{out: "\n@@EXIT@@ 3\n"}
	got, err := Exec(context.Background(), c, "echo it's; exit 3")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.script, `"${SHELL:-/bin/sh}" -lc 'echo it'\''s; exit 3' </dev/null 2>&1`) {
		t.Fatalf("script:\n%s", c.script)
	}
	if got.ExitCode != 3 || got.Output != "" {
		t.Fatalf("got %+v", got)
	}
	if _, err := Exec(context.Background(), c, "  "); err == nil {
		t.Fatal("an empty command ran")
	}
}

func TestParseExecReadsTheOutputTheCodeAndTheCut(t *testing.T) {
	got, err := parseExec("a\n@@EXIT@@ 9\nb\n\n@@EXIT@@ 2\n")
	if err != nil || got.Output != "a\n@@EXIT@@ 9\nb\n" || got.ExitCode != 2 {
		t.Fatalf("the last marker is the real one: %+v (%v)", got, err)
	}
	long := strings.Repeat("x", MaxExecOutput+1)
	got, err = parseExec(long + "\n@@EXIT@@ \n")
	if err != nil || !got.Truncated || len(got.Output) != MaxExecOutput || got.ExitCode != -1 {
		t.Fatalf("cut: truncated=%v len=%d code=%d (%v)", got.Truncated, len(got.Output), got.ExitCode, err)
	}
	if _, err := parseExec("no marker"); err == nil {
		t.Fatal("an answer with no exit code passed")
	}
}
