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

const progressWidget = `format: 1
name: disk
summary: How full the disk is.
requires: {engine: ">= 1.8"}
fits: [canvas, stack]
source: {kind: command, run: disk-usage, every: 60s, parse: json}
view: {kind: progress, value: "{{json.used}}", goal: "{{json.total}}", format: bytes, warn: 80, crit: 95}
sizes: [small, medium]
default_size: small
`

func TestAProgressRingMeasuresAgainstANumberOrAField(t *testing.T) {
	plain := edited(t, progressWidget, "parse: json", "parse: number", `value: "{{json.used}}", goal: "{{json.total}}"`, "goal: 8")
	bare := edited(t, plain, "goal: 8, ", "")
	for name, body := range map[string]string{"a field": progressWidget, "a number": plain, "no goal": bare} {
		if _, problems := Load(writeWidget(t, t.TempDir(), "disk", body)); len(problems) != 0 {
			t.Fatalf("%s: %v", name, problems)
		}
	}
	if Grows(ViewProgress) {
		t.Fatal("a progress ring fills its frame")
	}
}

func TestAProgressRingRefusesAGoalItCannotMeasureAgainst(t *testing.T) {
	goal := `goal: "{{json.total}}"`
	cases := []struct{ name, from, to, want string }{
		{"zero", goal, "goal: 0", "view.goal 0 must be above 0"},
		{"negative", goal, "goal: -4", "view.goal -4 must be above 0"},
		{"words", goal, "goal: plenty", `view.goal plenty is a number, or a template such as "{{json.total}}"`},
		{"another template", goal, `goal: "{{inputs.total}}"`, "template {{inputs.total}} in view.goal names json.<path>"},
		{"a field of another view", "format: bytes", "window: 1h", "view.window is not a field of the progress view"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantOneProblem(t, edited(t, progressWidget, tc.from, tc.to), tc.want)
		})
	}
	number := edited(t, progressWidget, "parse: json", "parse: number", `value: "{{json.used}}", `, "")
	wantOneProblem(t, number, "view.goal reads a field only when source.parse is json: write a number")
}

const uptimeWidget = `format: 1
name: site
summary: How often the site answered today.
requires: {engine: ">= 1.8"}
fits: [canvas, stack]
source: {kind: url, url: "https://example.com/health", every: 60s}
view: {kind: uptime, ok: "< 300", warn: "< 500", window: 24h, slices: 48}
sizes: [medium, wide]
default_size: medium
`

func TestAnUptimeBarLoadsOverAnythingAStatusViewReads(t *testing.T) {
	source := `source: {kind: url, url: "https://example.com/health", every: 60s}`
	rules := `ok: "< 300", warn: "< 500", `
	bodies := map[string]string{
		"a url": uptimeWidget,
		"text": edited(t, uptimeWidget, source, "source: {kind: command, run: service-state, every: 60s}",
			rules, `ok: '== "running"', `),
		"json": edited(t, uptimeWidget, source, "source: {kind: command, run: service-state, every: 60s, parse: json}",
			rules, `value: "{{json.state}}", `),
		"defaults": edited(t, uptimeWidget, rules+"window: 24h, slices: 48", ""),
	}
	for name, body := range bodies {
		if _, problems := Load(writeWidget(t, t.TempDir(), "site", body)); len(problems) != 0 {
			t.Fatalf("%s: %v", name, problems)
		}
	}
	if !Grows(ViewUptime) {
		t.Fatal("an uptime bar is as tall as its strip")
	}
}

func TestAnUptimeBarRefusesWhatItsHistoryCannotHold(t *testing.T) {
	cases := []struct{ name, from, to, want string }{
		{"few slices", "slices: 48", "slices: 3", "view.slices 3 is outside 4 to 120"},
		{"many slices", "slices: 48", "slices: 121", "view.slices 121 is outside 4 to 120"},
		{"half a slice", "slices: 48", "slices: 4.5", "view.slices 4.5 is outside 4 to 120"},
		{"a short window", "window: 24h", "window: 5m", "view.window 5m is outside 10m to 168h"},
		{"a long window", "window: 24h", "window: 200h", "view.window 200h is outside 10m to 168h"},
		{"a rule", `ok: "< 300"`, "ok: up", "view.ok up is not a rule"},
		{"a threshold", "slices: 48", "crit: 95", "view.crit is not a field of the uptime view"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantOneProblem(t, edited(t, uptimeWidget, tc.from, tc.to), tc.want)
		})
	}
}

const gridWidget = `format: 1
name: services
summary: Every service, up or not.
requires: {engine: ">= 1.8"}
fits: [canvas, stack]
source: {kind: command, run: service-states, every: 60s, parse: json}
view: {kind: grid, items: "{{json.services}}", name: "{{item.host}}", state: "{{item.ms}}", ok: "< 100", warn: "< 1000"}
sizes: [medium, large]
default_size: medium
`

func TestAGridLoadsOverAJSONList(t *testing.T) {
	bare := edited(t, gridWidget, `, items: "{{json.services}}", name: "{{item.host}}", state: "{{item.ms}}", ok: "< 100", warn: "< 1000"`, "")
	for name, body := range map[string]string{"every field": gridWidget, "defaults": bare} {
		if _, problems := Load(writeWidget(t, t.TempDir(), "services", body)); len(problems) != 0 {
			t.Fatalf("%s: %v", name, problems)
		}
	}
	if Grows(ViewGrid) {
		t.Fatal("a grid fills its frame with its cells")
	}
}

func TestAGridRefusesTemplatesThatReadNoItem(t *testing.T) {
	cases := []struct{ name, from, to, want string }{
		{"a plain list name", `items: "{{json.services}}"`, "items: services", `view.items "services" names the list as one template`},
		{"two templates", `items: "{{json.services}}"`, `items: "{{json.a}}{{json.b}}"`, "names the list as one template"},
		{"a fixed name", `name: "{{item.host}}"`, "name: api", `view.name "api" reads each item: write it like "{{item.name}}"`},
		{"a fixed state", `state: "{{item.ms}}"`, "state: up", `view.state "up" reads each item: write it like "{{item.state}}"`},
		{"lines", "parse: json", "parse: lines", `view.kind "grid" takes json`},
		{"a value", `ok: "< 100"`, `value: "{{json.a}}"`, "view.value is not a field of the grid view"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantOneProblem(t, edited(t, gridWidget, tc.from, tc.to), tc.want)
		})
	}
}

const topWidget = `format: 1
name: processes
summary: The processes using the most CPU.
requires: {engine: ">= 1.8"}
fits: [canvas, stack]
source: {kind: command, run: process-list, every: 30s, parse: json}
view: {kind: top, items: "{{json.processes}}", name: "{{item.command}}", value: "{{item.cpu}}", limit: 8, sort: desc, unit: "%", max: 100, warn: 50, crit: 90}
sizes: [medium, large]
default_size: medium
`

func TestATopListLoadsOverAJSONList(t *testing.T) {
	bare := edited(t, topWidget, `items: "{{json.processes}}", name: "{{item.command}}", `, "",
		`, limit: 8, sort: desc, unit: "%", max: 100, warn: 50, crit: 90`, "")
	for name, body := range map[string]string{"every field": topWidget, "only a value": bare} {
		if _, problems := Load(writeWidget(t, t.TempDir(), "processes", body)); len(problems) != 0 {
			t.Fatalf("%s: %v", name, problems)
		}
	}
	if !Grows(ViewTop) {
		t.Fatal("a top list is as tall as its rows")
	}
}

func TestATopListRefusesWhatItCannotSort(t *testing.T) {
	cases := []struct{ name, from, to, want string }{
		{"no value", `value: "{{item.cpu}}", `, "", "a top view needs view.value: the number of each item"},
		{"a fixed value", `value: "{{item.cpu}}"`, "value: cpu", `view.value "cpu" reads each item: write it like "{{item.value}}"`},
		{"no rows", "limit: 8", "limit: 0", "view.limit 0 is outside 1 to 50"},
		{"too many rows", "limit: 8", "limit: 51", "view.limit 51 is outside 1 to 50"},
		{"half a row", "limit: 8", "limit: 2.5", "view.limit 2.5 is outside 1 to 50"},
		{"an order", "sort: desc", "sort: random", `view.sort "random" is one of desc, asc, none`},
		{"a scale", "max: 100", "max: full", "view.max is full, and it has to be a number"},
		{"lines", "parse: json", "parse: lines", `view.kind "top" takes json`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantOneProblem(t, edited(t, topWidget, tc.from, tc.to), tc.want)
		})
	}
}

const timeseriesWidget = `format: 1
name: latency
summary: How long the API takes to answer, over time.
requires: {engine: ">= 1.8"}
fits: [canvas]
source: {kind: command, run: api-latency, every: 30s, parse: json}
view: {kind: timeseries, value: "{{json.p95}}", unit: ms, range: 24h}
sizes: [medium, large, wide]
default_size: large
`

func TestATimeSeriesLoadsOverANumberOrJSON(t *testing.T) {
	plain := edited(t, timeseriesWidget, "parse: json", "parse: number", `value: "{{json.p95}}", `, "")
	bare := edited(t, plain, ", unit: ms, range: 24h", "")
	for name, body := range map[string]string{"json": timeseriesWidget, "number": plain, "defaults": bare} {
		if _, problems := Load(writeWidget(t, t.TempDir(), "latency", body)); len(problems) != 0 {
			t.Fatalf("%s: %v", name, problems)
		}
	}
	if Grows(ViewTimeseries) {
		t.Fatal("a time series fills its frame: the chart takes the height it has")
	}
}

func TestATimeSeriesRefusesWhatTheAppCannotDraw(t *testing.T) {
	cases := []struct{ name, from, to, want string }{
		{"a range the app keeps no history for", "range: 24h", "range: 30d", `view.range "30d" is one of 1h, 24h, 7d`},
		{"a window, which is a stat card's", "range: 24h", "window: 24h", "view.window is not a field of the timeseries view"},
		{"no value", `value: "{{json.p95}}", `, "", "view.value picks what to show out of the JSON"},
		{"text", "parse: json", "parse: text", `view.kind "timeseries" takes number, json`},
		{"a format", "unit: ms", "format: fast", `view.format "fast": the timeseries view takes plain, percent, bytes, duration`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantOneProblem(t, edited(t, timeseriesWidget, tc.from, tc.to), tc.want)
		})
	}
}

const heatmapWidget = `format: 1
name: commits
summary: Commits a day over the last months.
requires: {engine: ">= 1.8"}
fits: [canvas]
source: {kind: command, run: commits-by-day, every: 10m, parse: json}
view: {kind: heatmap, items: "{{json.days}}", date: "{{item.day}}", value: "{{item.commits}}", unit: commits}
sizes: [medium, wide, large]
default_size: wide
`

func TestAHeatmapLoadsOverAJSONList(t *testing.T) {
	bare := edited(t, heatmapWidget, `, items: "{{json.days}}", date: "{{item.day}}", value: "{{item.commits}}", unit: commits`, "")
	for name, body := range map[string]string{"every field": heatmapWidget, "defaults": bare} {
		if _, problems := Load(writeWidget(t, t.TempDir(), "commits", body)); len(problems) != 0 {
			t.Fatalf("%s: %v", name, problems)
		}
	}
	if Grows(ViewHeatmap) {
		t.Fatal("a heatmap fills its frame: the frame decides how many weeks it draws")
	}
}

func TestAHeatmapRefusesWhatTheAppCannotDraw(t *testing.T) {
	cases := []struct{ name, from, to, want string }{
		{"a date that reads no item", `date: "{{item.day}}"`, "date: today", `view.date "today" reads each item: write it like "{{item.date}}"`},
		{"a value that reads the answer", `value: "{{item.commits}}"`, `value: "{{json.total}}"`, "view.value"},
		{"items that are no template", `items: "{{json.days}}"`, "items: days", `view.items "days" names the list as one template`},
		{"lines", "parse: json", "parse: lines", `view.kind "heatmap" takes json`},
		{"a field of another view", "unit: commits", "limit: 5", "view.limit is not a field of the heatmap view"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantOneProblem(t, edited(t, heatmapWidget, tc.from, tc.to), tc.want)
		})
	}
}
