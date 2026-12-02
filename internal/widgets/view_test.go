package widgets

import (
	"encoding/json"
	"strings"
	"testing"
)

const gaugeView = `view:
  kind: gauge
  value: "{{json.used}}"
  min: 0
  max: 100
  unit: "%"
  warn: 80
  crit: 95
`

const gaugeWidget = `format: 1
name: load
summary: Disk use as a gauge.
requires: {engine: ">= 1.1"}
fits: [canvas]
source:
  kind: command
  run: disk-usage
  every: 60s
  parse: json
` + gaugeView + `sizes: [small, medium]
default_size: small
`

const statusWidget = `format: 1
name: health
summary: Whether the site answers.
requires: {engine: ">= 1.1"}
fits: [canvas]
source:
  kind: url
  url: https://example.com/health
  every: 30s
view: {kind: status, ok: "< 300", warn: "< 500"}
sizes: [small]
default_size: small
`

const branchesView = `view:
  kind: list
  item: {title: "{{item}}", link: "https://example.com/branches/{{item}}"}
`

const branchesWidget = `format: 1
name: branches
summary: The branches of a repository.
requires: {engine: ">= 1.1"}
fits: [canvas]
source: {kind: command, run: git-branches, every: 60s, parse: lines}
` + branchesView + `sizes: [medium]
default_size: medium
`

func TestEveryViewLoadsWhenWrittenRight(t *testing.T) {
	cases := map[string]struct{ folder, body string }{
		"gauge":     {"load", gaugeWidget},
		"status":    {"health", statusWidget},
		"list":      {"branches", branchesWidget},
		"number":    {"load", edited(t, gaugeWidget, gaugeView, "view: {kind: number, value: \"{{json.disk.used}}\", format: bytes}\n")},
		"sparkline": {"load", edited(t, gaugeWidget, gaugeView, "view: {kind: sparkline, value: \"{{json.used}}\", max: 100}\n")},
		"text":      {"branches", edited(t, branchesWidget, branchesView, "view: {kind: text, wrap: false, tail: 50}\n")},
		"web":       {"health", edited(t, statusWidget, `view: {kind: status, ok: "< 300", warn: "< 500"}`, "view: {kind: web, zoom: 1.5}")},
		"json list": {"branches", edited(t, branchesWidget,
			"parse: lines}", "parse: json}",
			`title: "{{item}}"`, `title: "{{item.name}}", status: "{{item.state}}"`)},
		"status text": {"health", edited(t, statusWidget,
			"  every: 30s\n", "  every: 30s\n  parse: text\n",
			`ok: "< 300", warn: "< 500"`, `ok: '== "up"'`)},
		"status text by number": {"health", edited(t, statusWidget,
			"  every: 30s\n", "  every: 30s\n  parse: text\n",
			`ok: "< 300", warn: "< 500"`, `ok: "== 200", warn: "!= 0"`)},
	}
	for name, tc := range cases {
		if _, problems := Load(writeWidget(t, t.TempDir(), tc.folder, tc.body)); len(problems) != 0 {
			t.Errorf("%s: %v", name, problems)
		}
	}
}

func TestEachViewRuleReportsItsOwnProblem(t *testing.T) {
	cases := []struct {
		name, folder, fixture string
		edits                 []string
		want                  string
	}{
		{"value missing for JSON", "load", gaugeWidget, []string{"  value: \"{{json.used}}\"\n", ""}, "view.value picks what to show out of the JSON"},
		{"value names something else", "load", gaugeWidget, []string{`"{{json.used}}"`, `"{{inputs.used}}"`}, "template {{inputs.used}} in view.value names json.<path>"},
		{"value without JSON", "load", gaugeWidget, []string{"parse: json", "parse: number"}, "view.value only applies when source.parse is json"},
		{"min not below max", "load", gaugeWidget, []string{"  max: 100\n", "  max: 0\n"}, "view.max 0 must be above view.min 0"},
		{"warn not a number", "load", gaugeWidget, []string{"warn: 80", "warn: high"}, "view.warn is high, and it has to be a number"},
		{"unknown view key", "load", gaugeWidget, []string{"  crit: 95\n", "  crit: 95\n  colour: red\n"}, "view.colour is not a field of the gauge view"},
		{"format unknown", "load", gaugeWidget, []string{gaugeView, "view: {kind: number, value: \"{{json.used}}\", format: hex}\n"}, `view.format "hex": the number view takes plain, percent, bytes, duration`},
		{"status rule unreadable", "health", statusWidget, []string{`ok: "< 300"`, `ok: "fine"`}, "view.ok fine is not a rule"},
		{"status compares text by size", "health", statusWidget, []string{`ok: "< 300"`, `ok: '< "up"'`}, `view.ok < "up" is not a rule`},
		{"status compares a text output by size", "health", statusWidget, []string{"  every: 30s\n", "  every: 30s\n  parse: text\n", `ok: "< 300", warn: "< 500"`, `ok: "< 300"`}, `view.ok "< 300" compares by size, and this url source gives text: use == or !=`},
		{"web with a parse", "health", statusWidget, []string{"  every: 30s\n", "  every: 30s\n  parse: text\n", `view: {kind: status, ok: "< 300", warn: "< 500"}`, "view: {kind: web}"}, "the web view loads the page itself: remove source.parse"},
		{"zoom too large", "health", statusWidget, []string{`view: {kind: status, ok: "< 300", warn: "< 500"}`, "view: {kind: web, zoom: 3}"}, "view.zoom 3 is above 2"},
		{"item field on lines", "branches", branchesWidget, []string{`title: "{{item}}"`, `title: "{{item.name}}"`}, "only JSON items have fields"},
		{"item key unknown", "branches", branchesWidget, []string{`{{item}}"}`, `{{item}}", colour: red}`}, "view.item.colour is not a field of a list item"},
		{"item template needs an input", "branches", branchesWidget, []string{`title: "{{item}}"`, `title: "{{inputs.repo}}"`}, "template {{inputs.repo}} in view.item.title needs inputs.repo"},
		{"tail too long", "branches", branchesWidget, []string{branchesView, "view: {kind: text, tail: 5000}\n"}, "view.tail 5000 is outside 1 to 2000 lines"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := edited(t, tc.fixture, tc.edits...)
			_, problems := Load(writeWidget(t, t.TempDir(), tc.folder, body))
			if len(problems) != 1 || !strings.Contains(problems[0].Message, tc.want) {
				t.Fatalf("want one problem containing %q, got %v", tc.want, problems)
			}
			if problems[0].Line == 0 {
				t.Fatalf("the problem names no line: %v", problems[0])
			}
		})
	}
}

func TestAViewKeepsItsFieldsInJSON(t *testing.T) {
	w, problems := Load(writeWidget(t, t.TempDir(), "load", gaugeWidget))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	body, err := json.Marshal(w.View)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"kind":"gauge","unit":"%","value":"{{json.used}}","min":0,"max":100,"warn":80,"crit":95}`
	if string(body) != want {
		t.Fatalf("got  %s\nwant %s", body, want)
	}
}

const buttonWidget = `format: 1
name: say
summary: Says hello when its tile is pressed.
requires: {engine: ">= 1.9"}
fits: [canvas]
source: {kind: command, run: say, args: [hello], every: manual}
view: {kind: button, icon: speaker.wave.2.fill, label: Say hello}
sizes: [small]
default_size: small
`

func TestAButtonLoadsOverAManualCommand(t *testing.T) {
	w, problems := Load(writeWidget(t, t.TempDir(), "say", buttonWidget))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if w.View.Icon != "speaker.wave.2.fill" || w.View.Label != "Say hello" {
		t.Fatalf("got %+v", w.View)
	}
	body, err := json.Marshal(w.View)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"kind":"button","icon":"speaker.wave.2.fill","label":"Say hello"}`; string(body) != want {
		t.Fatalf("got  %s\nwant %s", body, want)
	}
}

func TestAButtonMayAskToBeHeld(t *testing.T) {
	w, problems := Load(writeWidget(t, t.TempDir(), "say", edited(t, buttonWidget, "label: Say hello", "label: Say hello, hold: true")))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if w.View.Hold == nil || !*w.View.Hold {
		t.Fatalf("got %+v", w.View)
	}
}

func TestAButtonRunsOnlyWhenPressed(t *testing.T) {
	cases := []struct {
		name  string
		edits []string
		want  string
	}{
		{"on a timer", []string{"every: manual", "every: 60s"}, "a button runs its command when it is pressed: write source.every: manual"},
		{"over a stream", []string{"every: manual", "mode: stream"}, "a stream runs all the time: remove source.mode"},
		{"over a url", []string{"{kind: command, run: say, args: [hello], every: manual}", "{kind: url, url: https://example.com, every: 60s}"},
			`view.kind "button" takes kind:command, and this url source gives status`},
		{"unknown key", []string{"label: Say hello", "colour: red"}, "view.colour is not a field of the button view: it takes kind, hold, icon, label"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Load(writeWidget(t, t.TempDir(), "say", edited(t, buttonWidget, tc.edits...)))
			if len(problems) != 1 || !strings.Contains(problems[0].Message, tc.want) {
				t.Fatalf("want one problem containing %q, got %v", tc.want, problems)
			}
			if problems[0].Line == 0 {
				t.Fatalf("the problem names no line: %v", problems[0])
			}
		})
	}
}

const toggleWidget = `format: 1
name: lamp
summary: The desk lamp, on or off.
requires: {engine: ">= 1.9"}
fits: [canvas]
source: {kind: command, run: lamp, args: [state], every: 10s}
view:
  kind: toggle
  icon: lightbulb.fill
  is_on: '== "on"'
  turn_on: {run: lamp, args: ["on"]}
  turn_off: {run: lamp off, shell: true, timeout: 5s}
sizes: [small]
default_size: small
`

func TestAToggleLoadsWithItsTwoCommands(t *testing.T) {
	w, problems := Load(writeWidget(t, t.TempDir(), "lamp", toggleWidget))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if w.View.TurnOn == nil || w.View.TurnOn.Run != "lamp" || w.View.TurnOn.Args[0] != "on" {
		t.Fatalf("turn_on: %+v", w.View.TurnOn)
	}
	if w.View.TurnOff == nil || !w.View.TurnOff.Shell || w.View.TurnOff.Timeout != "5s" {
		t.Fatalf("turn_off: %+v", w.View.TurnOff)
	}
	body, err := json.Marshal(w.View)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"kind":"toggle","icon":"lightbulb.fill","is_on":"== \"on\"","turn_on":{"run":"lamp","args":["on"]},"turn_off":{"run":"lamp off","shell":true,"timeout":"5s"}}`
	if string(body) != want {
		t.Fatalf("got  %s\nwant %s", body, want)
	}
}

func TestAPressFollowsTheRulesOfACommand(t *testing.T) {
	cases := []struct {
		name  string
		edits []string
		want  string
	}{
		{"no turn_off", []string{"  turn_off: {run: lamp off, shell: true, timeout: 5s}\n", ""}, "a toggle view needs view.turn_off: the command a press runs"},
		{"no run", []string{`{run: lamp, args: ["on"]}`, `{args: ["on"]}`}, "view.turn_on needs run: the program or shell line it runs"},
		{"spaces without shell", []string{`{run: lamp, args: ["on"]}`, `{run: lamp on}`}, `view.turn_on.run "lamp on" has spaces: put each argument in view.turn_on.args`},
		{"a script", []string{`{run: lamp, args: ["on"]}`, `{run: lamp, script: on.sh}`}, "view.turn_on.script is not a field of what a press runs: it takes args, run, shell, target, timeout"},
		{"a schedule", []string{`{run: lamp, args: ["on"]}`, `{run: lamp, every: 5s}`}, "view.turn_on.every is not a field of what a press runs"},
		{"a template in run", []string{`{run: lamp, args: ["on"]}`, `{run: "{{inputs.tool}}"}`}, "view.turn_on.run cannot hold {{inputs.tool}}"},
		{"an undeclared input", []string{`args: ["on"]}`, `args: ["{{inputs.room}}"]}`}, "template {{inputs.room}} in view.turn_on.args[0] needs inputs.room"},
		{"timeout too long", []string{"timeout: 5s", "timeout: 1h"}, "view.turn_off.timeout 1h is above the 10m maximum"},
		{"a bad target", []string{"timeout: 5s", "target: moon"}, `view.turn_off.target "moon": write local, {machine: <name>} or {workspace: <name>}`},
		{"rule unreadable", []string{`'== "on"'`, "lit"}, "view.is_on lit is not a rule"},
		{"rule by size over text", []string{`'== "on"'`, `"> 0"`}, `view.is_on "> 0" compares by size, and this command source gives text: use == or !=`},
		{"lines", []string{"every: 10s", "every: 10s, parse: lines"}, `view.kind "toggle" takes text, number, json, and this command source gives lines`},
		{"JSON without a value", []string{"every: 10s", "every: 10s, parse: json"}, "view.value picks what to show out of the JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Load(writeWidget(t, t.TempDir(), "lamp", edited(t, toggleWidget, tc.edits...)))
			if len(problems) != 1 || !strings.Contains(problems[0].Message, tc.want) {
				t.Fatalf("want one problem containing %q, got %v", tc.want, problems)
			}
			if problems[0].Line == 0 {
				t.Fatalf("the problem names no line: %v", problems[0])
			}
		})
	}
}

const buttonsWidget = `format: 1
name: pad
summary: A few things to press.
requires: {engine: ">= 1.9"}
fits: [canvas]
source: {kind: none}
view:
  kind: buttons
  columns: 2
  buttons:
    - {label: Hello, icon: hand.wave, run: say, args: [hello]}
    - {label: Empty trash, run: "rm -rf ~/.Trash/*", shell: true, hold: true}
sizes: [medium]
default_size: medium
`

func TestAButtonGridLoadsOverASourceThatReadsNothing(t *testing.T) {
	w, problems := Load(writeWidget(t, t.TempDir(), "pad", buttonsWidget))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if len(w.View.Buttons) != 2 || w.View.Buttons[0].Run != "say" || w.View.Buttons[1].Hold == nil || !*w.View.Buttons[1].Hold {
		t.Fatalf("got %+v", w.View.Buttons)
	}
	if !WidgetRunsCode(w) || RunsCode(w.Source) {
		t.Fatal("a grid runs code through its view, not its source")
	}
	body, err := json.Marshal(w.View)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"kind":"buttons","buttons":[{"label":"Hello","icon":"hand.wave","run":"say","args":["hello"]},` +
		`{"label":"Empty trash","hold":true,"run":"rm -rf ~/.Trash/*","shell":true}],"columns":2}`
	if string(body) != want {
		t.Fatalf("got  %s\nwant %s", body, want)
	}
	source, err := json.Marshal(w.Source)
	if err != nil {
		t.Fatal(err)
	}
	if string(source) != `{"kind":"none"}` {
		t.Fatalf("got %s", source)
	}
}

func TestEachGridRuleReportsItsOwnProblem(t *testing.T) {
	hello := "    - {label: Hello, icon: hand.wave, run: say, args: [hello]}\n"
	cases := []struct {
		name  string
		edits []string
		want  string
	}{
		{"no buttons", []string{"  buttons:\n", "", hello, "", "    - {label: Empty trash, run: \"rm -rf ~/.Trash/*\", shell: true, hold: true}\n", ""}, "a buttons view needs view.buttons"},
		{"too many", []string{hello, strings.Repeat(hello, 12)}, "view.buttons has 13 buttons, and a grid holds at most 12"},
		{"no label", []string{"label: Hello, ", ""}, "view.buttons[0] needs label: the words on the button"},
		{"no run", []string{"icon: hand.wave, run: say, args: [hello]", "icon: star"}, "view.buttons[0] needs run: the program or shell line it runs"},
		{"spaces", []string{"run: say, args: [hello]", "run: say hello"}, `view.buttons[0].run "say hello" has spaces: put each argument in view.buttons[0].args`},
		{"unknown key", []string{"run: say,", "run: say, every: 5s,"}, "view.buttons[0].every is not a field of a button: it takes args, hold, icon, label, run, shell, target, timeout"},
		{"columns", []string{"columns: 2", "columns: 9"}, "view.columns 9 is outside 1 to 6"},
		{"over a command", []string{"source: {kind: none}", "source: {kind: command, run: date, every: manual}"}, `view.kind "buttons" takes kind:none, and this command source gives text`},
		{"none takes no field", []string{"{kind: none}", "{kind: none, every: 5s}"}, "source.every is not a field of a none source"},
		{"none under a text view", []string{"  kind: buttons\n  columns: 2\n  buttons:\n" + hello + "    - {label: Empty trash, run: \"rm -rf ~/.Trash/*\", shell: true, hold: true}\n", "  kind: text\n"}, `view.kind "text" takes text, lines, ansi, and this none source gives a screen`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Load(writeWidget(t, t.TempDir(), "pad", edited(t, buttonsWidget, tc.edits...)))
			if len(problems) != 1 || !strings.Contains(problems[0].Message, tc.want) {
				t.Fatalf("want one problem containing %q, got %v", tc.want, problems)
			}
		})
	}
}

const launcherWidget = `format: 1
name: status
summary: Opens the status page.
requires: {engine: ">= 1.9"}
fits: [canvas]
source: {kind: none}
view: {kind: launcher, icon: safari, label: Status, url: "https://example.com/status"}
sizes: [small]
default_size: small
`

func TestALauncherOpensAPageASessionOrAWorkspace(t *testing.T) {
	opens := `url: "https://example.com/status"`
	for _, view := range []string{opens, "workspace: alice, session: main", "session: notes", "workspace: alice"} {
		w, problems := Load(writeWidget(t, t.TempDir(), "status", edited(t, launcherWidget, opens, view)))
		if len(problems) != 0 {
			t.Fatalf("%s: %v", view, problems)
		}
		if WidgetRunsCode(w) {
			t.Fatalf("%s: a launcher runs nothing", view)
		}
	}
}

func TestALauncherOpensOneThingAndOnlyAWebAddress(t *testing.T) {
	opens := `url: "https://example.com/status"`
	cases := []struct{ name, view, want string }{
		{"empty", `url: ""`, "a launcher view needs something to open"},
		{"a file", `url: "file:///etc/passwd"`, `view.url "file:///etc/passwd" starts with http:// or https://`},
		{"no scheme", "url: example.com", `view.url "example.com" starts with http:// or https://`},
		{"no host", `url: "https://"`, `view.url "https://" starts with http:// or https://`},
		{"two things", opens + ", session: main", "view.url opens a web page, so the launcher takes no workspace or session beside it"},
		{"a template", `workspace: "{{context.workspace}}"`, "view.workspace cannot hold a template: it names one thing to open"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Load(writeWidget(t, t.TempDir(), "status", edited(t, launcherWidget, opens, tc.view)))
			if len(problems) != 1 || !strings.Contains(problems[0].Message, tc.want) {
				t.Fatalf("want one problem containing %q, got %v", tc.want, problems)
			}
			if problems[0].Line == 0 {
				t.Fatalf("the problem names no line: %v", problems[0])
			}
		})
	}
}
