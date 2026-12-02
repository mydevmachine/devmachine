package widgets

import (
	"strings"
	"testing"
)

const selectWidget = `format: 1
name: fan
summary: How fast the fan turns.
requires: {engine: ">= 1.8"}
fits: [canvas]
source: {kind: command, run: fan, args: [speed], every: 10s}
view:
  kind: select
  icon: fan
  options:
    - {label: "Off", value: 0, run: fan, args: ["0"]}
    - {label: Low, value: 1, run: fan, args: ["1"]}
    - {label: High, value: 2, run: fan set 2, shell: true, timeout: 5s}
sizes: [medium]
default_size: medium
`

func TestASelectLoadsWithOneCommandPerOption(t *testing.T) {
	w, problems := Load(writeWidget(t, t.TempDir(), "fan", selectWidget))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if len(w.View.Options) != 3 || w.View.Options[1].Label != "Low" || w.View.Options[1].Args[0] != "1" {
		t.Fatalf("options: %+v", w.View.Options)
	}
	if got := w.View.Options[0].reads(); got != "0" {
		t.Fatalf("an option with a value reads that value, got %q", got)
	}
	names := []string{}
	for _, named := range w.View.actions() {
		names = append(names, named.label)
	}
	if strings.Join(names, " ") != "view.options[0] view.options[1] view.options[2]" {
		t.Fatalf("every option is a command a press runs, got %v", names)
	}
}

func TestAnOptionWithNoValueReadsItsLabel(t *testing.T) {
	plain := edited(t, selectWidget, "value: 0, ", "", "value: 1, ", "", "value: 2, ", "")
	w, problems := Load(writeWidget(t, t.TempDir(), "fan", plain))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if got := w.View.Options[2].reads(); got != "high" {
		t.Fatalf("got %q", got)
	}
}

func TestEachSelectRuleReportsItsOwnProblem(t *testing.T) {
	one := "  options:\n    - {label: Only, run: fan, args: [\"1\"]}\n"
	many := "  options:\n" + strings.Repeat("    - {label: Again, run: fan}\n", 13)
	all := selectWidget[strings.Index(selectWidget, "  options:"):strings.Index(selectWidget, "sizes:")]
	cases := []struct {
		name  string
		edits []string
		want  string
	}{
		{"no options", []string{all, ""}, "a select view needs view.options"},
		{"one option", []string{all, one}, "view.options has 1 option, and a select needs at least 2"},
		{"too many", []string{all, many}, "view.options has 13 options, and a select holds at most 12"},
		{"no label", []string{"label: Low, ", ""}, "view.options[1] needs label: the words of the option"},
		{"no run", []string{`run: fan, args: ["1"]`, `args: ["1"]`}, "view.options[1] needs run: the program or shell line it runs"},
		{"an unknown field", []string{"label: Low,", "label: Low, hold: true,"}, "view.options[1].hold is not a field of an option: it takes args, label, run, shell, target, timeout, value"},
		{"the same state twice", []string{"value: 1,", "value: 0,"}, `view.options[1] reads the same state as view.options[0] ("0")`},
		{"a value that is a list", []string{"value: 1,", "value: [1],"}, "view.options[1].value must be text or a number"},
		{"spaces without shell", []string{`run: fan, args: ["1"]`, "run: fan 1"}, `view.options[1].run "fan 1" has spaces: put each argument in view.options[1].args`},
		{"timeout too long", []string{"timeout: 5s", "timeout: 1h"}, "view.options[2].timeout 1h is above the 10m maximum"},
		{"lines", []string{"every: 10s", "every: 10s, parse: lines"}, `view.kind "select" takes text, number, json, and this command source gives lines`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Load(writeWidget(t, t.TempDir(), "fan", edited(t, selectWidget, tc.edits...)))
			if len(problems) != 1 || !strings.Contains(problems[0].Message, tc.want) {
				t.Fatalf("want one problem containing %q, got %v", tc.want, problems)
			}
		})
	}
}
