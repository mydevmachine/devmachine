package widgets

import (
	"strings"
	"testing"
)

const logWidget = `format: 1
name: errors
summary: The last errors of the service log.
requires: {engine: ">= 1.9"}
fits: [canvas, stack]
source: {kind: command, run: service-log, every: 30s}
view: {kind: log, pattern: "error|timeout", ignore_case: true, tail: 50}
sizes: [medium, large, wide]
default_size: large
`

func TestALogLoadsOverTextLinesAndAStream(t *testing.T) {
	bare := edited(t, logWidget, `, pattern: "error|timeout", ignore_case: true, tail: 50`, "")
	lines := edited(t, logWidget, "every: 30s", "every: 30s, parse: lines")
	stream := edited(t, logWidget, "every: 30s", "mode: stream")
	for name, body := range map[string]string{"every field": logWidget, "no pattern": bare, "lines": lines, "a stream": stream} {
		if _, problems := Load(writeWidget(t, t.TempDir(), "errors", body)); len(problems) != 0 {
			t.Fatalf("%s: %v", name, problems)
		}
	}
	if Grows(ViewLog) {
		t.Fatal("a log fills its frame and follows its last line")
	}
}

func TestALogRefusesAPatternItCannotRead(t *testing.T) {
	long := strings.Repeat("a", LogPatternMax+1)
	cases := []struct{ name, from, to, want string }{
		{"an open group", `"error|timeout"`, `"(error"`, `view.pattern "(error" is not a regular expression: missing closing )`},
		{"an open class", `"error|timeout"`, `"[a-"`, `view.pattern "[a-" is not a regular expression`},
		{"too long", `"error|timeout"`, long, "view.pattern is 201 characters long, and a pattern holds at most 200"},
		{"too many lines", "tail: 50", "tail: 5000", "view.tail 5000 is outside 1 to 2000 lines"},
		{"a number", "every: 30s", "every: 30s, parse: number", `view.kind "log" takes text, lines, ansi`},
		{"a field of another view", "tail: 50", "wrap: false", "view.wrap is not a field of the log view"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantOneProblem(t, edited(t, logWidget, tc.from, tc.to), tc.want)
		})
	}
}
