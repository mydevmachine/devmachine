package widgets

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestUnknownTarget(t *testing.T) {
	names := TargetNames{Machines: []string{"main"}, Workspaces: []string{"alice"}}
	cases := []struct {
		target Target
		want   string
	}{
		{Target{}, ""},
		{Target{Local: true}, ""},
		{Target{Machine: "main"}, ""},
		{Target{Workspace: "alice"}, ""},
		{Target{Machine: "{{inputs.machine}}"}, ""},
		{Target{Machine: "ghost"}, `source.target names machine "ghost", which config.yml does not have`},
		{Target{Workspace: "bob"}, `source.target names workspace "bob", which config.yml does not have`},
	}
	for _, tc := range cases {
		if got := UnknownTarget(Source{Kind: SourceCommand, Target: tc.target}, names); got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.target, got, tc.want)
		}
	}
}

func TestBoardTargetProblemsPointAtTheTarget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "home.yml")
	b, problems := ParseBoard(path, []byte(inlineBoard))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	got := BoardTargetProblems(b, path, TargetNames{Machines: []string{"main"}})
	if len(got) != 1 || got[0].Line != 10 || !strings.Contains(got[0].Message, `disk: source.target names workspace "alice"`) {
		t.Fatalf("got %v", got)
	}
	if got := BoardTargetProblems(b, path, TargetNames{Workspaces: []string{"alice"}}); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

const toggleBoard = `format: 1
surface: home
widgets:
  - id: lamp
    title: Lamp
    source: {kind: command, run: lamp, args: [state], every: 10s}
    view:
      kind: toggle
      turn_on: {run: lamp, args: ["on"]}
      turn_off: {run: lamp, args: ["off"], target: {workspace: alice}}
    frame: {x: 24, y: 24, w: 160, h: 160}
    size: small
    minimized: false
    z: 1
`

func TestAToggleWrittenInABoardIsValidAndItsPressTargetsAreChecked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "home.yml")
	b, problems := ParseBoard(path, []byte(toggleBoard))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if problems := ValidateBoard(b, path, func(string) (Entry, bool) { return Entry{}, false }); len(problems) != 0 {
		t.Fatal(problems)
	}
	got := BoardTargetProblems(b, path, TargetNames{Machines: []string{"main"}})
	if len(got) != 1 || got[0].Line == 0 || !strings.Contains(got[0].Message, `lamp: view.turn_off.target names workspace "alice"`) {
		t.Fatalf("got %v", got)
	}
	if got := BoardTargetProblems(b, path, TargetNames{Workspaces: []string{"alice"}}); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}
