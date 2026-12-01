package widgets

import (
	"strings"
	"testing"
)

const statWidget = `format: 1
name: requests
summary: Requests a second, and how they moved.
requires: {engine: ">= 1.8"}
fits: [canvas, stack]
source: {kind: command, run: request-rate, every: 30s, parse: json}
view: {kind: stat, value: "{{json.rate}}", unit: req/s, window: 6h, good: up, warn: 9000, crit: 12000}
sizes: [small, medium]
default_size: medium
`

// wantOneProblem loads a widget from the folder its own name asks for.
func wantOneProblem(t *testing.T, body, want string) {
	t.Helper()
	name := strings.TrimPrefix(strings.Split(body, "\n")[1], "name: ")
	_, problems := Load(writeWidget(t, t.TempDir(), name, body))
	if len(problems) != 1 || !strings.Contains(problems[0].Message, want) {
		t.Fatalf("want one problem containing %q, got %v", want, problems)
	}
	if problems[0].Line == 0 {
		t.Fatalf("the problem names no line: %v", problems[0])
	}
}

func TestAStatCardLoadsOverANumberOrJSON(t *testing.T) {
	plain := edited(t, statWidget, "parse: json", "parse: number", `value: "{{json.rate}}", `, "")
	bare := edited(t, plain, ", window: 6h, good: up, warn: 9000, crit: 12000", "")
	for name, body := range map[string]string{"json": statWidget, "number": plain, "defaults": bare} {
		if _, problems := Load(writeWidget(t, t.TempDir(), "requests", body)); len(problems) != 0 {
			t.Fatalf("%s: %v", name, problems)
		}
	}
	if Grows(ViewStat) {
		t.Fatal("a stat card fills its frame: its chart takes the height it has")
	}
}

func TestAStatCardRefusesWhatTheAppCannotDraw(t *testing.T) {
	cases := []struct{ name, from, to, want string }{
		{"a short window", "window: 6h", "window: 30s", "view.window 30s is outside 1m to 24h"},
		{"a long window", "window: 6h", "window: 48h", "view.window 48h is outside 1m to 24h"},
		{"days", "window: 6h", "window: 2d", "view.window 2d is not a duration such as 1h"},
		{"a bare number", "window: 6h", "window: 60", "view.window 60 is not a duration such as 1h"},
		{"a direction", "good: up", "good: sideways", `view.good "sideways" is one of up, down, none`},
		{"a threshold", "warn: 9000", "warn: high", "view.warn is high, and it has to be a number"},
		{"no value", `value: "{{json.rate}}", `, "", "view.value picks what to show out of the JSON"},
		{"text", "parse: json", "parse: text", `view.kind "stat" takes number, json`},
		{"a field of another view", "unit: req/s", "min: 0", "view.min is not a field of the stat view"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantOneProblem(t, edited(t, statWidget, tc.from, tc.to), tc.want)
		})
	}
}
