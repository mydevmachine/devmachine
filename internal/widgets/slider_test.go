package widgets

import (
	"strings"
	"testing"
)

const sliderWidget = `format: 1
name: volume
summary: The volume of the speakers.
requires: {engine: ">= 1.8"}
fits: [canvas]
source: {kind: command, run: volume, args: [get], every: 10s, parse: number}
view:
  kind: slider
  icon: speaker.wave.2.fill
  min: 0
  max: 100
  step: 5
  unit: "%"
  set: {run: 'volume set "$DM_INPUT_VALUE"', shell: true}
sizes: [medium]
default_size: medium
`

func TestASliderLoadsWithItsRangeAndItsSetCommand(t *testing.T) {
	w, problems := Load(writeWidget(t, t.TempDir(), "volume", sliderWidget))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if w.View.Set == nil || !w.View.Set.Shell || !strings.Contains(w.View.Set.Run, "$DM_INPUT_VALUE") {
		t.Fatalf("set: %+v", w.View.Set)
	}
	if step, ok := floatOf(w.View.Step); !ok || step != 5 {
		t.Fatalf("step: %v", w.View.Step)
	}
	if got := len(w.View.actions()); got != 1 || w.View.actions()[0].label != "view.set" {
		t.Fatalf("a slider has one command a press runs, got %v", w.View.actions())
	}
}

func TestASliderWithNoRangeMovesFromZeroToAHundred(t *testing.T) {
	plain := edited(t, sliderWidget, "  min: 0\n  max: 100\n  step: 5\n", "")
	if _, problems := Load(writeWidget(t, t.TempDir(), "volume", plain)); len(problems) != 0 {
		t.Fatal(problems)
	}
}

func TestEachSliderRuleReportsItsOwnProblem(t *testing.T) {
	cases := []struct {
		name  string
		edits []string
		want  string
	}{
		{"no set", []string{"  set: {run: 'volume set \"$DM_INPUT_VALUE\"', shell: true}\n", ""}, "a slider view needs view.set: the command a press runs"},
		{"min above max", []string{"min: 0", "min: 200"}, "view.max 100 must be above view.min 200"},
		{"an empty range", []string{"max: 100", "max: 0"}, "view.max 0 must be above view.min 0"},
		{"no step", []string{"step: 5", "step: 0"}, "view.step 0 must be above 0"},
		{"a step wider than the range", []string{"step: 5", "step: 500"}, "view.step 500 is wider than the range 0 to 100"},
		{"a step that is words", []string{"step: 5", "step: big"}, "view.step is big, and it has to be a number"},
		{"a template in the shell line", []string{"volume set \"$DM_INPUT_VALUE\"", "volume set {{inputs.level}}"}, "view.set.run is a shell line, so it cannot hold {{inputs.level}}"},
		{"a schedule on set", []string{"shell: true}", "shell: true, every: 5s}"}, "view.set.every is not a field of what a press runs"},
		{"lines", []string{"parse: number", "parse: lines"}, `view.kind "slider" takes text, number, json, and this command source gives lines`},
		{"JSON without a value", []string{"parse: number", "parse: json"}, "view.value picks what to show out of the JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Load(writeWidget(t, t.TempDir(), "volume", edited(t, sliderWidget, tc.edits...)))
			if len(problems) != 1 || !strings.Contains(problems[0].Message, tc.want) {
				t.Fatalf("want one problem containing %q, got %v", tc.want, problems)
			}
		})
	}
}

func TestASlidersSetCommandNamesAMachineConfigHas(t *testing.T) {
	board := `format: 1
surface: home
widgets:
  - id: volume
    title: Volume
    source: {kind: command, run: volume, args: [get], every: 10s, parse: number}
    view:
      kind: slider
      set: {run: volume, args: [set], target: {machine: gone}}
    frame: {x: 0, y: 0, w: 320, h: 160}
    size: medium
    minimized: false
    z: 1
`
	b, problems := ParseBoard("home.yml", []byte(board))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if problems := ValidateBoard(b, "home.yml", func(string) (Entry, bool) { return Entry{}, false }); len(problems) != 0 {
		t.Fatal(problems)
	}
	found := BoardTargetProblems(b, "home.yml", TargetNames{Machines: []string{"main"}})
	if len(found) != 1 || !strings.Contains(found[0].Message, `view.set.target names machine "gone"`) {
		t.Fatalf("got %v", found)
	}
}
