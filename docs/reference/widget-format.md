# The widget format

A widget is a folder in a package with one file in it, `widget.yml`. It
says where the data comes from and how the app draws it. There is no code
in a widget. See [Widgets](../concepts/widgets.md) for what a widget is,
and [why widgets come from packages](../how-it-works/widgets-come-from-packages.md).

## The layout

```
my-package/
  package.yml        widgets: widgets
  tasks/main.yml
  widgets/
    usage/
      widget.yml
```

`package.yml` names the folder with [`widgets:`](package-format.md#widgets).
Each folder directly inside it that holds a `widget.yml` is one widget. Its
full name is `<package>/<folder>`, for example `claude-code/usage`.

## `widget.yml`

```yaml
format: 1
name: usage
summary: Coding-agent usage windows.
requires: {engine: ">= 1.0"}
fits: [canvas, stack, slot]
context: {}
inputs:
  harness: {type: string, default: claude, summary: Which coding agent.}
source:
  kind: provider
  name: app/harness-usage
  with: {harness: "{{inputs.harness}}"}
  every: 60s
view: {kind: app.harness-usage}
sizes: [small, medium, wide]
default_size: medium
places: [home]
```

| Field | Required | What it is |
| --- | --- | --- |
| `format` | yes | The shape of this file. This CLI reads format 1. |
| `name` | yes | The folder's name: lower case letters, digits and dashes. |
| `summary` | yes | One line. It is what `widgets list` prints. |
| `requires.engine` | yes | The engine versions the widget works with, as `">= 1.0"`, `"> 1.0"` or `"= 1.0"`. |
| `fits` | yes | The layouts it can be drawn in: `canvas`, `stack`, `slot` (the menu bar), `tabs` (the menu bar popover). |
| `context` | no | The context keys it reads, each `required` or `optional`. A widget sees only the keys it declares. |
| `inputs` | no | Values a person sets on each copy: `type` (`string`, `number`, `boolean` or `choice`), `default`, `summary`. A choice also takes `from` and `many`: see [Choice inputs](#choice-inputs). |
| `source` | yes | Where the data comes from: `kind` and the fields of that kind. See [Sources](#sources). |
| `view` | yes | How it is drawn: `kind` and that view's fields. See [Views](#views). |
| `sizes` | yes | The presets it takes. |
| `default_size` | yes | The preset a new copy gets. One of `sizes`. |
| `places` | no | Areas the app adds it to once, the first time it is available. Each must be an area the widget fits. Removing it from there is final. |
| `single` | no | `true`: a board holds it at most once. The app's workspace list is one. |

A value in `source.with` can hold `{{inputs.<name>}}` or
`{{context.<key>}}`. The input or key it names has to be declared.

### Choice inputs

A `choice` input is picked from a list the app fills from live data, so
the app can offer a checklist or a picker on any widget without knowing
the widget:

```yaml
inputs:
  machines: {type: choice, from: machines, many: true, summary: Which machines; none shows all.}
```

- `from` says where the options come from: `machines` (the machines in
  `config.yml`), `workspaces` (the workspaces in `config.yml`) or
  `harnesses` (the coding agents that report usage: `claude`, `codex`).
- `many: true` makes the value a list of names; left out, or `[]`, it
  means all of them. Without `many` the value is one name; left out, it
  means the first option.
- A template sees a list joined with commas (`main,backup`), and so does
  `$DM_INPUT_<NAME>` in a shell line. An `app/…` provider gets the list
  itself.
- A widget with a choice input needs `requires.engine: ">= 1.5"`: an
  older app cannot show the choices.

## Sources

`source.kind` picks one of five kinds. A key that belongs to another kind
is a mistake, for example `source.url is not a field of a command source`.

### `provider`

Data the app already has: the clock, your sessions, your machines, coding agent
usage. `name`, `with` (the provider's arguments) and `every` (at least the
provider's minimum). It works without adding its package. An app provider
(`app/…`) takes no `target` and no `timeout`: it is the app's own data.

A provider can also be a package's own command, written
`<package>/<command>` — see [package providers](#package-providers) below.

#### Package providers

A package can let its widgets read one of its own commands, declared under
`providers` in its `package.yml` (see [the package
format](package-format.md#providers)):

```yaml
requires: {engine: ">= 1.3"}
inputs:
  machine: {type: string, summary: Which machine.}
source:
  kind: provider
  name: devmachine-app/stats
  with: {path: /}
  target: {machine: "{{inputs.machine}}"}
  every: 60s
view: {kind: gauge, value: "{{json.disk.used_percent}}", unit: "%"}
```

- `name` is `<package>/<command>`. A widget in a package reads only that
  package's own providers. A widget written in a board reads any
  package's.
- `target` is required, `{machine: <name>}` or `{workspace: <name>}`. A
  package's command runs on a machine, never on your computer, so `local`
  is refused.
- `every` is at least the provider's `min_every`, or `manual`.
- `with` becomes arguments after the command, one `--<key> <value>` pair
  per key, keys sorted: the widget above runs `stats --path /`. A key is
  lower case letters, digits, dashes and underscores; a value is any text,
  and may hold `{{inputs.x}}` or `{{context.x}}`.
- `timeout` stops a run that takes longer, default `30s`, at most `10m`.
- The answer is one JSON object, read like `parse: json`: draw it with a
  view that takes `json`, and pick the value with `view.value`.
- `requires.engine` must refuse engine 1.2, which cannot run it.
- The package has to be added to that machine or workspace and synced;
  until then `widgets list` names the command to add it.

### `command`

```yaml
source:
  kind: command
  run: df
  args: [-h, /]
  target: {machine: "{{inputs.machine}}"}
  every: 60s
  parse: text
```

- `run` is one program, or `script` is a file: one of the two. In a
  package widget `script` is relative to `package.yml` and must stay in the
  package, and every account must be able to run it (`chmod 755`): on a
  workspace it runs as that workspace's account. In a widget written in a
  board it is an absolute path on the target.
- `args` are passed to the program one by one; no shell reads them, so a
  space or a `;` in one is just a character. A `run` with spaces is refused:
  put the arguments in `args`, or set `shell: true`, and `run` becomes a
  shell line.
- `run` never holds a template: a value must not pick the program, and a
  value written into a shell line would run as code. Without a shell, put
  templates in `args`. For a program that takes options, put `--` before
  a templated argument (`args: [--, "{{inputs.path}}"]`), so a value that
  starts with `-` is not read as an option.
- A shell line takes no `args`. It reads each value from an environment
  variable the app sets: `DM_INPUT_` or `DM_CONTEXT_` followed by the name
  in upper case, with any character other than A–Z and 0–9 turned into
  `_`. So `inputs.max_lines` is `$DM_INPUT_MAX_LINES`, and
  `context.workspace` is `$DM_CONTEXT_WORKSPACE`. An input name holds only
  lower case letters, digits and `_`, so no two inputs share a variable.
  Write it in double quotes:
  `run: 'tail -n "$DM_INPUT_MAX_LINES" /var/log/syslog'`. The shell never
  reads the value as code, unless you hand it to a program that does:
  `eval`, `sh -c`, `ssh <host> …`, `awk`, `xargs`, `perl -e`,
  `python -c` — or bash arithmetic: `$(( ))`, `(( ))`, `let`,
  `[[ … -gt … ]]` and `declare -i` run a value such as `a[$(id)]` as a
  command. That is your own line's code, so keep values out of those.
  `/bin/sh` on a Mac is bash, so the arithmetic rule applies there too:
  check that a value is a number with `case` or `[ … ]` first, as in
  `case $DM_INPUT_MAX_LINES in ''|*[!0-9]*) exit 1;; esac`.
- A context key's variable holds text: a `machine`, `workspace` or
  `session` key holds its name, a `repo` key holds `owner/name`, and a
  `path` or `string` key holds the value itself.
- Without a shell, `run` cannot start with `-` or hold `=`: it would read
  as an option or a variable to set, not a program.
- `target` is `local` (the computer the app runs on, the default),
  `{machine: <name>}` or `{workspace: <name>}`. A machine or a workspace is
  reached through `devmachine run --no-log`; the app never opens its own
  SSH. Widget runs always use `--no-log`: their values would otherwise
  land in [the command log](commands.md#the-command-log).
- `every` is how often: a duration of at least `5s`, or `manual` for a ▶
  button. `timeout` is `30s` unless you say otherwise, at most `10m`.
- `parse` says how the output is read: `text`, `lines`, `number`, `json`
  or `ansi` (text with colours). A non-zero exit or output that does not
  parse is an error; the widget keeps its last good value and shows why.
- `mode: stream` runs a command that keeps printing, such as `tail -f`,
  while the widget is on screen. It takes no `every` and no `timeout`,
  parses `text`, `lines` or `ansi`, and keeps the last `keep` lines (200
  by default, at most 2000).

### `url`

```yaml
source: {kind: url, url: "https://example.com/health", every: 30s, parse: status}
```

A GET request. `parse` is `status` (the HTTP code and how long it took,
the default), `text` or `json`. `every` at least `5s`; `timeout` as for a
command. A url widget works without adding its package: it installs
nothing and runs nothing on a machine.

### `prompt`

```yaml
source:
  kind: prompt
  harness: claude
  prompt: Summarise what changed in the repository today.
  target: {workspace: alice}
```

Asks a coding agent, `claude` or `codex`, without a conversation, on the
target, and shows the answer as Markdown. `every` is `manual` unless you
set one, at least `5m`: every run costs tokens. `timeout` is `5m` by
default. Only one run of a widget happens at a time.

`permission_mode` sets what the coding agent may do while it answers, such as
search the web or change files, in the coding agent's own words. Leave it out
and the coding agent runs as it does by default.

```yaml
source:
  kind: prompt
  harness: claude
  permission_mode: auto
  prompt: Search the web for this week's Go release notes and summarise them.
```

| Coding agent | `permission_mode` | The app runs it as |
| --- | --- | --- |
| `claude` | `manual`, `dontAsk`, `plan`, `acceptEdits`, `auto`, `bypassPermissions` | `claude -p --permission-mode <value> -- <prompt>` |
| `codex` | `read-only`, `workspace-write`, `danger-full-access` | `codex exec … --sandbox <value> -- <prompt>` |
| `codex` | `approve-for-me`, `dangerously-bypass-approvals-and-sandbox` | `codex exec … --<value> -- <prompt>` |

`bypassPermissions`, `danger-full-access` and
`dangerously-bypass-approvals-and-sandbox` run without any check. A widget
with one of them runs only when you press refresh: its `every` must be
`manual`, which is the default for a prompt, and so must a board entry's
`every`. A widget with `permission_mode` needs `requires.engine: ">= 1.6"`.
See [a prompt widget's permission mode](../how-it-works/a-prompt-widgets-permission-mode.md).

### `session`

```yaml
source: {kind: session, target: {workspace: alice}, session: main, every: 2s}
```

A read-only copy of what a session's screen shows, read every `every` (at
least `2s`). Draw it with the `terminal` view; a click opens the session in
the app.

### Templates

`{{inputs.<name>}}` and `{{context.<key>}}` can go in `args`, target
names, `url`, `prompt` and `session`, never in `run` (a shell line reads
them from `$DM_INPUT_…` and `$DM_CONTEXT_…` instead). The input or key has to be
declared. `{{item}}` works only inside a list view's `item`.

## Views

A view draws what a source gives. `devmachine widgets schema` lists which
outputs each view takes; a view that cannot draw the source is refused.

| View | Draws | Fields |
| --- | --- | --- |
| `text` | `text`, `lines`, `ansi` | `wrap` (true unless `false`), `tail` (last N lines, 1–2000) |
| `number` | `number`, `json`, `app/open-pull-requests` | `value`, `unit`, `format`: `plain`, `percent`, `bytes`, `duration`; `hide_zero` (draw nothing at 0) |
| `gauge` | `number`, `json` | `value`, `min` (0), `max` (100), `unit`, `warn`, `crit` |
| `status` | `status`, `number`, `json`, `text` | `value`, `ok`, `warn` rules |
| `list` | `lines`, `json` (an array) | `item: {title, subtitle, status, link}` |
| `sparkline` | `number`, `json` | `value`, `unit`, `max`; the app keeps the last 120 points |
| `stat` | `number`, `json` | `value`, `unit`, `format`, `window` (1m–24h, default 1h), `good`: `up`, `down`, `none`; `warn`, `crit` |
| `progress` | `number`, `json` | `value`, `goal` (a number, or a `{{json.path}}` template; default 100), `unit`, `format`, `warn`, `crit` (percent of the goal) |
| `uptime` | `status`, `number`, `json`, `text`: a state, checked on every run | `value`, `ok`, `warn` rules, `window` (10m–168h, default 24h), `slices` (4–120, default 48) |
| `grid` | `json` (an array, or an object holding one) | `items`, `name` (`{{item.name}}`), `state` (`{{item.state}}`), `ok`, `warn` rules |
| `top` | `json` (an array, or an object holding one) | `value` (required, `{{item.cpu}}`), `items`, `name` (`{{item.name}}`), `limit` (1–50, default 5), `sort`: `desc`, `asc`, `none`; `unit`, `format`, `max`, `warn`, `crit` |
| `timeseries` | `number`, `json` | `value`, `unit`, `format`, `range`: `1h` (default), `24h`, `7d` |
| `heatmap` | `json` (an array, or an object holding one) | `items`, `date` (`{{item.date}}`), `value` (`{{item.value}}`), `unit`, `format` |
| `markdown` | `text` (a prompt's answer, or any text) | none |
| `web` | any `url` source; it loads the page itself | `zoom` (0.5–2, default 1), `border` (default true; `false` draws the page alone, with no card or title around it) |
| `terminal` | `ansi`, `text`, a `session` | `tail` |
| `log` | `text`, `lines`, `ansi`, or a stream | `pattern` (a regular expression), `ignore_case` (default false), `tail` (the last N lines kept, 1–2000, default 200) |
| `button` | a `command` source with `every: manual`; a press runs it | `icon`, `label`, `hold` (true: it runs only after a one second hold) |
| `toggle` | `text`, `number`, `json`: the state, on or off | `turn_on`, `turn_off` (both required), `is_on` rule, `value`, `icon`, `label` |
| `buttons` | nothing: it sits on `source: {kind: none}` | `buttons` (1 to 12, each `label`, `icon`, `hold` and a command), `columns` (1–6) |
| `launcher` | nothing: it sits on `source: {kind: none}` | one of `url`, `workspace` + `session`, `session`, `workspace`; `icon`, `label` |
| `slider` | `text`, `number`, `json`: the value now | `set` (required), `min` (0), `max` (100), `step` (1), `value`, `unit`, `icon`, `label` |
| `select` | `text`, `number`, `json`: which option is the current one | `options` (2 to 12, each `label`, `value` and a command), `value`, `icon`, `label` |

**Picking a value out of JSON.** With `parse: json`, `number`, `gauge`,
`status`, `sparkline`, `stat`, `progress` and `uptime` need `value`, a template naming a field:
`value: "{{json.disk.used}}"`. Without `parse: json`, `value` is refused.
A `top` view's `value` is different: it is read once per item, so it is
written `{{item.cpu}}`.

**Status rules.** `ok` and `warn` compare the value: `"< 300"`, `">= 99.5"`,
`'== "up"'`, `'!= "down"'`. Text compares only with `==` and `!=`, so a
source that gives text cannot use `<`, `<=`, `>` or `>=`. The first rule
that holds picks the colour; none holding means failing.

**List items.** Each line, or each element of a JSON array, is one item.
`{{item}}` is the whole item; `{{item.name}}` reads a field of a JSON
item. `title` is `{{item}}` unless you set it.

**The `log` view.** A `log` is the end of an output read as a log: the
lines that match a pattern, the matches marked, the newest line at the
bottom, and a count of how many lines matched.

```yaml
- id: errors
  title: Errors
  source: {kind: command, run: tail -n 500 /var/log/service.log, shell: true, every: 30s}
  view: {kind: log, pattern: "error|timeout", ignore_case: true, tail: 50}
  frame: {x: 24, y: 24, w: 640, h: 320}
  size: custom
```

With a `pattern`, only the lines it matches are drawn, and each match is
marked in the line. Without one every line is drawn. `tail` is how many of
those lines are kept, counted from the end, after the pattern chose them;
the count above them is of every matching line the source gave, kept or
not. `ignore_case: true` makes `error` match `ERROR`. Colour codes are
taken out before the pattern is tried.

`pattern` is a regular expression of at most 200 characters. The CLI
reads it with Go's engine and the app with the system's, so keep to what
both read: literals, classes (`[a-z]`, `\d`, `\w`, `\s`), groups,
`|`, `*`, `+`, `?`, `{n,m}`, `^`, `$` and `\b`. Lookaheads and
backreferences are refused here. A pattern that cannot be read is a
problem on the board, never a widget that silently shows every line.

Over a stream (`mode: stream`) the view filters the lines the stream
keeps (`source.keep`), so `tail` can only show fewer than that.

**Dashboard views.** `stat`, `progress`, `uptime`, `grid`, `top`, `timeseries` and `heatmap` read a number at a
glance, with its past, its goal or its parts. They are part of
engine 1.9, so a `widget.yml` with one needs `requires.engine: ">= 1.9"`. See [dashboard widgets](../how-it-works/dashboard-widgets.md).

`warn` and `crit` colour the number amber and red, and they read in the
order you write them: `warn` below `crit` means a high value is the bad one
(`warn: 80, crit: 95` for a disk), `crit` below `warn` means a low one is
(`warn: 30, crit: 10` for a battery). With neither, nothing is coloured.
`gauge` keeps its older rule: a high value is the bad one.

**Stat.** One big number with its unit, how it moved, and its past as a
line under it.

```yaml
- id: memory
  title: Memory in use
  source: {kind: command, run: memory-used, every: 30s, parse: number}
  view: {kind: stat, format: bytes, window: 1h, good: down, warn: 12000000000}
  frame: {x: 24, y: 24, w: 320, h: 160}
  size: medium
```

The change is the value now against the oldest value the app still has
inside `window`, as an amount and a percent with an arrow. `good` says
which way is good news: `up` (the default) colours a rise green and a fall
red, `down` the other way round, `none` colours neither. A change from 0
shows no percent.

The app keeps this past itself, and **only while the widget is on
screen**: a widget on a Home page you are not looking at, a minimized one
or a closed app records nothing, and the gap is never filled in later.
Until it holds two values inside the window the card says "Collecting
history…", and the change names the real age of the older value ("in
12m"), not the window it has not filled yet.

**Progress.** A value against a goal, as a ring with the percent in the
middle.

```yaml
- id: disk
  title: Disk
  source:
    kind: command
    run: disk-usage
    every: 5m
    parse: json
  view: {kind: progress, value: "{{json.used}}", goal: "{{json.total}}", format: bytes, warn: 80, crit: 95}
  frame: {x: 360, y: 24, w: 160, h: 160}
  size: small
```

`goal` is a number above 0, or one template that reads the goal out of the
same JSON answer; without it the goal is 100, so a source that already
gives a percent needs none. Past the goal the ring stays full and the
percent keeps counting (150%). A goal that turns out to be 0 draws an empty
ring and "–". Here `warn` and `crit` compare the **percent of the goal**,
not the value, so the same thresholds hold on a small disk and a large one.

**Uptime.** How often a check was up, as a strip of slices over a window,
with the share of checks that were up.

```yaml
- id: site
  title: Site
  source: {kind: url, url: "https://example.com/health", every: 60s}
  view: {kind: uptime, ok: "< 300", warn: "< 500", window: 24h, slices: 48}
  frame: {x: 24, y: 200, w: 480}
  size: auto
```

Every run of the source is one check. `ok` and `warn` are the rules of a
`status` view. Without them an address is up when it answers below 400,
and anything else is read by its word: `ok`, `up`, `healthy`, `running`,
`online`, `active`, `pass`, `passing`, `success`, `ready`, `true`, `yes`,
`on` or a number above 0 is up; `warn`, `warning`, `degraded`, `slow`,
`pending`, `starting` or `unknown` is a warning; anything else is down.
**A run that fails counts as down**: a timeout, a command that exits with
an error, an address that does not answer.

A slice is green when every check in it was up, amber when any was down or
a warning, red when at least half were down, and faint when it holds no
check. A slice that was not all up is also drawn shorter, and a press on a
slice says what it holds. The percent counts checks, not slices, and is
cut, never rounded up: `100%` means no check was down.

The app keeps this history itself, and **only while the widget is on
screen**. A Home page you are not looking at, a minimized widget or a
closed app checks nothing, and those slices stay faint: they are not
counted as up and not as down. The bar says how far back its checks really
reach ("over 3h"), so a bar added an hour ago never claims a day.

**Grid.** One small coloured cell for each item of a JSON array, with how
many are up, a warning or down.

```yaml
- id: services
  title: Services
  source: {kind: command, run: service-states, every: 60s, parse: json}
  view: {kind: grid, items: "{{json.services}}", name: "{{item.name}}", state: "{{item.state}}"}
  frame: {x: 24, y: 320, w: 320, h: 160}
  size: medium
```

`items` names the array inside the answer; leave it out when the answer
is the array. `name` and `state` are filled once per item, like a list
item's templates, and default to `{{item.name}}` and `{{item.state}}`.
`ok` and `warn` are status rules on the state (`ok: "< 100"`); without
them the state is read by its word, as an uptime bar reads one. An item no
rule passes is down.

Cells fill the frame. In a frame wide enough each cell carries its name;
otherwise the cells are squares, and a press on one shows its name and
state where the counts are. A frame too small for every item ends in a
`+N` count.

**Top.** The items of a JSON array by their number, each with a bar.

```yaml
- id: processes
  title: Top processes
  source: {kind: command, run: process-list, every: 30s, parse: json}
  view: {kind: top, name: "{{item.command}}", value: "{{item.cpu}}", unit: "%", limit: 5}
  frame: {x: 360, y: 320, w: 320}
  size: auto
```

`value` is required and names the number of each item. `sort` is `desc`
(the largest first, the default), `asc`, or `none` to keep the list's own
order; `limit` cuts the list after sorting. Items with the same number
keep the order they came in. Each bar is as long as the item's share of
`max`, or of the largest row shown when `max` is not set. `warn` and
`crit` colour each row by its number.

An item whose value is not a number is left out, never drawn as 0. If no
item has a number, the widget says so.

A `timeseries` view is one value's history as a line chart, larger than a
stat card's, with the lowest, the highest and the last value written out.

```yaml
- id: latency
  title: API latency
  source: {kind: command, run: api-latency, every: 30s, parse: json}
  view: {kind: timeseries, value: "{{json.p95}}", unit: ms, range: 24h}
  frame: {x: 24, y: 24, w: 640, h: 320}
  size: custom
```

The chart has three ranges to pick from on the widget itself: the last
hour, the last 24 hours and the last 7 days. `range` is the one it opens
on. A frame too small for the picker draws that range only.

The app keeps this history itself, in three layers of at most 120 points
each: one point per 30 seconds for the hour, one per 12 minutes for the
day, one per 84 minutes for the week. A point is the last value read in
its slice of time. So a widget never holds more than 360 points, and a
spike shorter than a slice may not show in the longer ranges.

History is written **only while the widget is on screen**. A Home page you
are not looking at, a minimized widget or a closed app records nothing,
and the line jumps straight across the gap: nothing is filled in later.
With fewer than two points in a range the chart says "Collecting
history…" and shows the value now.

A `heatmap` view is activity by day: one cell per day, darker the more
happened, in columns of weeks like a contribution calendar.

```yaml
- id: commits
  title: Commits
  source: {kind: command, run: commits-by-day, every: 10m, parse: json}
  view: {kind: heatmap, date: "{{item.day}}", value: "{{item.commits}}", unit: commits}
  frame: {x: 24, y: 24, w: 640, h: 160}
  size: wide
```

The source gives a JSON list, found the way a grid finds its own
(`items`). `date` and `value` are read once per item and default to
`{{item.date}}` and `{{item.value}}`. Unlike the other views, this past
comes from the source: the app keeps no history for a heatmap.

A date is a day (`2026-03-01`), an ISO 8601 time (`2026-03-01T14:30:00Z`,
with or without an offset or fractions of a second), or a Unix time in
seconds or milliseconds. A day is taken as written; a time is placed in
the day and hour of this Mac's time zone. Items on the same day are added
up. An item with no value counts as 1, so a plain list of times is a
count of events. An item whose date cannot be read, or whose value is
there but is not a number, is left out, and the widget says how many.

The frame decides what is drawn. A short frame draws one row of the last
days. A taller one draws weeks as columns, as many as fit, ending with
this week. A frame at least 420 points wide whose items carry times draws
the last 7 days by hour instead: one row per day, 24 columns. The legend
gives the scale from nothing to the highest cell, and a press on a cell,
or a finger slid across the cells, shows that cell's date and value.

**Control views.** `button`, `toggle`, `buttons`, `launcher`, `slider` and `select` are a tile to press, not an output
to read: the whole widget is the control, with no title row. `icon` is an SF Symbol name
(`play.fill` unless you set it; a name the system does not have draws the
default) and `label` is the widget's title unless you set it. They are part of engine 1.9, as
the `none` source kind and `border` on the `web` view are: a `widget.yml` with one needs
`requires.engine: ">= 1.9"`. The tile
shows the last run in its corner: running, done, or failed, and a press on
the failure opens the error. `hold: true` is for a command that ends or
removes something: the tile runs only after being held for a second, and
fills while it is held. See
[control widgets](../how-it-works/control-widgets.md).

```yaml
- id: say
  title: Say hello
  source: {kind: command, run: say, args: [hello], every: manual}
  view: {kind: button, icon: speaker.wave.2.fill, label: Say hello}
  frame: {x: 24, y: 24, w: 160, h: 160}
  size: small
```

**Toggle.** The source says whether the thing is on, and a press runs
`turn_on` or `turn_off`, whichever leaves the state shown. `is_on` is a
rule like a status rule (`'== "up"'`, `"> 0"`); with none, the words `on`,
`true`, `yes` and `1`, or a number other than 0, read as on. With
`parse: json`, `value` picks the field. The key is `is_on` because YAML
reads a bare `on` as true.

`turn_on` and `turn_off` each say what a press runs: `run`, `args`,
`shell`, `target` and `timeout`, with the rules of a command source. They
take no `script`, `every` or `parse`. After a press that worked the app
reads the state again at once.

```yaml
- id: lamp
  title: Desk lamp
  source: {kind: command, run: lamp, args: [state], every: 10s}
  view:
    kind: toggle
    icon: lightbulb.fill
    is_on: '== "on"'
    turn_on: {run: lamp, args: ["on"]}
    turn_off: {run: lamp, args: ["off"]}
  frame: {x: 200, y: 24, w: 160, h: 160}
  size: small
```

A toggle written in a board waits for one approval that covers the state
command and both presses; changing any of them asks again.

A `slider` sets a number. Its source reads the value now, the way a toggle
reads its state (text, a number, or JSON with `value`), and `set` is the
command that runs when you let go of the handle. `min`, `max` and `step`
are the range it moves in: 0 to 100 in steps of 1 unless you say otherwise.
`max` has to be above `min`, and `step` above 0 and no wider than the range.

```yaml
- id: volume
  title: Volume
  source: {kind: command, run: volume, args: [get], every: 10s, parse: number}
  view:
    kind: slider
    icon: speaker.wave.2.fill
    min: 0
    max: 100
    step: 5
    unit: "%"
    set: {run: 'volume set "$DM_INPUT_VALUE"', shell: true}
```

The chosen value never becomes part of a shell line. A `set` with
`shell: true` reads it as the environment variable `$DM_INPUT_VALUE`; a
`set` without `shell` gets it as one more word after its `args`
(`{run: volume, args: [set]}` runs `volume set 40`). It is always a number
inside the range, on a step: the app clamps and rounds it before anything
runs. `set` takes what a toggle's `turn_on` takes, and no template stands
for the value.

One approval covers the state command, the `set` command and the range
(`min`, `max`, `step`). The value itself is not part of it, or every move
of the handle would ask again.

A `select` is one of several named options. Its source reads which one is
the current one, and each option carries the command that choosing it runs.
`options` holds 2 to 12 of them, each with a `label` and the fields of a
toggle's `turn_on`.

```yaml
- id: fan
  title: Fan
  source: {kind: command, run: fan, args: [speed], every: 10s}
  view:
    kind: select
    icon: fan
    options:
      - {label: "Off", value: 0, run: fan, args: ["0"]}
      - {label: Low, value: 1, run: fan, args: ["1"]}
      - {label: High, value: 2, run: fan, args: ["2"]}
```

An option is the current one when the state reads as its `value`, or as its
`label` when it has no `value`; upper and lower case are the same, and `1`
matches `1.0`. A state no option reads as leaves none marked. Two options
that read the same state are refused. Write a label YAML could read as true
or false (`On`, `Off`, `Yes`, `No`) in quotes.

The options draw side by side when their words fit the frame, and as one
menu when they do not. Choosing an option runs its command, then reads the
state again; the option you chose is marked only once the state says so.

One approval covers the state command and every option, each with its
`label` at its place in the list, as for a grid of buttons. An option's
`value` only decides which one is marked, so changing it never asks again.

**Button grid.** `buttons` is several buttons in one widget. Nothing is
read, so its source is `{kind: none}`, the source kind that reads nothing
and takes no field. Each button has a `label`, and may have an `icon` and
`hold: true`; the rest of it is what a press runs, as in a toggle's
`turn_on`. The app picks how many columns fit best unless `columns` says.
A grid too small for its buttons scrolls rather than shrink them below
what a finger can hit.

```yaml
- id: pad
  title: Pad
  source: {kind: none}
  view:
    kind: buttons
    buttons:
      - {label: Hello, icon: hand.wave, run: say, args: [hello]}
      - {label: Calculator, icon: plus.forwardslash.minus, run: open, args: [-a, Calculator]}
      - {label: Empty trash, icon: trash.fill, run: "rm -rf ~/.Trash/*", shell: true, hold: true}
  frame: {x: 376, y: 24, w: 320, h: 160}
  size: medium
```

One approval covers every button, with its label and its `hold`.

**Launcher.** A tile that opens something and runs nothing, so it never
waits for approval. It opens one of:

- `url`: a web page, in your default browser. Only `http://` and
  `https://` addresses are taken.
- `workspace` and `session`: that session of that workspace, in the app.
- `session` alone: a session on your own computer.
- `workspace` alone: the workspace's sessions, side by side.

```yaml
- id: status
  title: Status page
  source: {kind: none}
  view: {kind: launcher, icon: safari, url: "https://example.com/status"}
  frame: {x: 720, y: 24, w: 160, h: 160}
  size: small
```

A launcher takes no template: it names one thing to open.

**Web.** The page is loaded in a private browser store that keeps no
cookies between launches, and reloaded on `every`. `source.parse` does
nothing here and is refused.

## A board

Where the widgets sit is a board: `<config>/boards/<area>.yml`. The app,
the CLI and an agent all read and write it.

```yaml
format: 1
surface: home
widgets:
  - id: clock
    type: devmachine-app/clock
    frame: {x: 24, y: 24, w: 320, h: 160}
    size: medium
    minimized: false
    z: 1
```

| Field | What it is |
| --- | --- |
| `id` | Unique on the board: lower case letters, digits and dashes. |
| `type` | The widget, `<package>/<widget>`. |
| `with` | Values for the widget's inputs. Left out when there are none. A choice of many takes a list: `with: {machines: [main, backup]}`; `[]` means all. |
| `title` | Optional, on an entry with a `type`: the title this copy shows instead of the widget's own. Never empty; take the key off to go back. |
| `every` | Optional, on an entry with a `type`: how often this copy runs, as a duration (`2m`) or, for any source but a provider, `manual`. Never below what the widget's source allows (`devmachine widgets schema` lists each minimum), and not on a stream. |
| `frame` | Position and size in points. `x` and `y` are 0 or more. `w` is at least the width of the smallest preset the widget takes. `h` is the same for a view that does not grow; a view that grows has no least height, only above zero. With `size: auto` the frame is `{x, y, w}` and `h` is left out (an `h` there is ignored and dropped on the next write). Without `auto`, `h` is required. |
| `size` | A preset, `custom` after a free resize, or `auto`. Left out, it is `custom`. `auto` makes the widget as tall as what it shows, and only a view that grows takes it (`app.summary`, `app.machines`, `app.harness-usage`, `text`, `number`, `status`, `list`, `markdown`, `uptime`, `top`). On a view that grows, `custom` or a preset with an `h` is a cap: the widget is never taller than its content. See [why a widget is as tall as what it shows](../how-it-works/why-a-widget-is-as-tall-as-what-it-shows.md). |
| `minimized` | `true` draws a pill with the title instead. |
| `z` | Higher is in front. |

A `type` no package provides is not an error: the app keeps the entry and
shows a placeholder, so a missing package never loses a layout. A widget
can also be written in place, with no `type` and no package: see below. A
widget has either a `type` or a `source` and a `view`, never both.

A widget written in the board owns its `title`, and sets how often it runs
in `source.every`; an `every` next to its `source` is refused.

A key the board does not know, at the top, in a widget or in a `frame`, is
a mistake, for example `unknown key "minimised" in a widget`. A typo is
caught instead of being dropped on the next write.

When the app or the CLI rewrites a board, comments in it are lost.

### A widget written in the board

```yaml
  - id: disk
    title: Disk on alice
    source: {kind: command, run: df, args: [-h, /], target: {workspace: alice}, every: 60s}
    view: {kind: text}
    sizes: [medium, wide]
    frame: {x: 24, y: 400, w: 320, h: 160}
    size: medium
    minimized: false
    z: 9
```

It needs a `title`, a `source` and a `view`, and takes `sizes` (all the
presets when left out) and `fits`. It has no `type`, no `with` and no
inputs, so a template can only name a context key the board's area gives.
A `script` is an absolute path on the target. Every source and view rule
above applies.

The app runs a `command`, `prompt` or `session` written in a board only
after you press **Allow** on it, and asks again whenever it changes. See
[why a widget an agent wrote waits for you](../how-it-works/why-an-agent-written-widget-waits.md).

### A board in a sidebar

The sidebar (`sidebar.yml`) and the Context tab (`context-sidebar.yml`)
are stacks: a list, drawn top to bottom in the order it is written. A
widget there has no `frame`, no `minimized` and no `z`.

```yaml
format: 1
surface: context-sidebar
widgets:
  - id: todo
    type: devmachine-app/todo
    size: auto
  - id: usage
    type: claude-code/usage
    size: medium
    collapsed: true
```

| Field | What it is |
| --- | --- |
| `id`, `type`, `with` | As on Home. A widget written in place (`title`, `source`, `view`) works here too. |
| `size` | A preset the widget takes, or `auto`. In a sidebar a widget is as wide as the panel and each preset row is 40pt high (`medium` is 80pt, `large` 160pt). `auto` makes it as tall as what it shows, and only a view that grows takes it (the app's sidebar views). Left out, it is `auto` for a view that grows and the widget's `default_size` otherwise. A widget written in place has no `default_size`: the CLI accepts a missing `size` there and writes none, and the app draws it at the first preset in its `sizes`, or `medium` when it lists none. |
| `collapsed` | `true` shows only its header, and nothing runs. Left out when false. |

A widget fits a sidebar when `stack` is in its `fits`; a widget written in
place fits every layout. A widget marked `single: true` appears once per
board.

When the file is missing, the app writes, and the CLI reads, these:

```yaml
format: 1
surface: sidebar
widgets:
  - id: workspaces
    type: devmachine-app/workspaces
    size: auto
```

and a `context-sidebar.yml` with, in this order, `shortcuts`,
`publish-port`, `monitors`, `shells`, `sub-agents`, `todo`,
`pull-requests`, `links` and `ask`, each `type: devmachine-app/<id>` and
`size: auto`.

`ask` (engine 1.8) asks a question about the session without writing to it,
through [`devmachine chat ask`](commands.md#chat). It reads the area's
`session`, `machine`, `workspace` and `harness`, and its provider
`app/session-ask` returns the session's latest ask: `chat`, the record, and
`messages`. A `context-sidebar.yml` written before engine 1.8 lists its
widgets itself, so it does not gain `ask`: add it with `devmachine widgets
add devmachine-app/ask --board context-sidebar`. A board that was never
written uses the default and has it.

### A board in the menu bar

The menu bar item is two boards, both lists drawn in the order they are
written.

`menubar.yml` is the title in the menu bar: at most 3 widgets, left to
right, each one line. An entry there has only `id`, `type`, `title`, `with`
and `every` (or `title`, `source` and `view` when written in place): no
`frame`, `size`, `minimized`, `collapsed` or `z`. Only four views draw there:
`text` (its first line, cut at 24 characters with "…"), `number`
(`hide_zero: true` draws nothing at 0), `status` (a dot and its label)
and `app.brand` ("❯_"). A widget fits it when `slot` is in its `fits` and
its view is one of those. Its widgets run while the app runs, with or
without a window, and never more often than every 30s: a shorter `every`
is raised to 30s.

```yaml
format: 1
surface: menubar
widgets:
  - id: brand
    type: devmachine-app/brand
  - id: open-pull-requests
    type: devmachine-app/open-pull-requests
```

`menubar-panel.yml` is the popover that opens when you click it: each
widget is one tab, titled with the widget's title. A tab fills the
popover, so a `size` there is kept but ignored, and `widgets validate`
warns about it; `frame`, `minimized`, `collapsed` and `z` are refused. A
widget fits it when `tabs` is in its `fits`. Its widgets run only while
the popover is open. The footer (Open, Stats, Published apps, the color
picker, Quit) is not a widget.

```yaml
format: 1
surface: menubar-panel
widgets:
  - id: pull-requests-panel
    type: devmachine-app/pull-requests-panel
  - id: usage-panel
    type: devmachine-app/usage-panel
```

A widget in the menu bar that waits for your approval shows "!" in its
place; its Allow card is in the popover, under an Approvals tab.

When either file is missing, the app writes, and the CLI reads, the two
boards above: they draw the menu bar as it always looked, "❯_" and the
open pull request count, and the Pull Requests and Usage tabs.

## What the engine offers

`devmachine widgets schema --json` prints all of this as JSON.

<!-- generated from the engine contract by `make widget-format`: start -->

Engine **1.10**. Widget format 1, board format 1.

### Sizes

One unit is 80pt; positions and free resizes snap to 8pt.

One preset row in a sidebar is 40pt high, and a widget there is as wide as the panel. `size: auto` makes a view that grows as tall as what it shows. On Home it does the same, and the frame has no `h`.

The menu bar holds at most 3 widgets, left to right, each one line drawn by one of the views `text`, `number`, `status`, `app.brand`. Text shows its first line, cut at 24 characters. A widget there runs at most every 30s. A tab in the menu bar popover fills it, so a `size` there is ignored.

| Preset | Units | Points |
| --- | --- | --- |
| `small` | 2×2 | 160×160 |
| `medium` | 4×2 | 320×160 |
| `tall` | 2×4 | 160×320 |
| `large` | 4×4 | 320×320 |
| `wide` | 8×2 | 640×160 |

### Areas

| Area | Layout | Status | Context it gives |
| --- | --- | --- | --- |
| `context-sidebar` | stack | available | `branch` (string, optional), `harness` (string, optional), `machine` (machine, always), `path` (path, optional), `repo` (repo, optional), `session` (session, always), `workspace` (workspace, optional) |
| `home` | canvas | available | none |
| `menubar` | slot | available | none |
| `menubar-panel` | tabs | available | none |
| `sidebar` | stack | available | `selected` (workspace, optional) |

### Context types

| Type | Fields |
| --- | --- |
| `machine` | `name` string |
| `path` | none |
| `repo` | `name` string, `owner` string |
| `session` | `harness` string?, `kind` string, `name` string |
| `string` | none |
| `workspace` | `machine` machine, `name` string, `path` path, `user` string |

### Inputs

| Type | Fields besides `type`, `default` and `summary` | A board's `with` value |
| --- | --- | --- |
| `boolean` | none | bool |
| `choice` | `from` enum, required, harnesses/machines/workspaces; `many` bool, default `false` | string, or a list of strings when many |
| `number` | none | number |
| `string` | none | string |

A choice takes its options from `harnesses` (claude, codex), `machines` (the machines in config.yml), `workspaces` (the workspaces in config.yml).

An entry with a `type` may also set `every` every; `title` string on a board: they change only that copy.

### Providers

| Provider | Arguments | Context it needs | Minimum `every` | Returns |
| --- | --- | --- | --- | --- |
| `app/agent-approvals` | none | none | 5s | `waiting` list |
| `app/agent-sessions` | none | none | 5s | `sessions` list |
| `app/agent-usage-summary` | none | none | 5s | `harnesses` list, `models` list, `today` number, `week` number |
| `app/brand` | none | none | 5s | `mark` string |
| `app/clock` | none | none | 5s | `date` string, `host` string, `time` string |
| `app/harness-usage` | `harness` string, required | none | 5s | `error` string?, `harness` string, `windows` list |
| `app/machines` | `machines` list, optional | none | 5s | `list` machine_stats |
| `app/open-pull-requests` | none | none | 5s | `count` number |
| `app/publish-port` | none | none | 5s | `available` bool |
| `app/pull-request-checks` | none | none | 5s | `error` string?, `pull_requests` list |
| `app/pull-requests-panel` | none | none | 5s | `error` string?, `owners` list, `pull_requests` list |
| `app/quick-prompt` | none | none | 5s | `chat` object? |
| `app/scheduled-tasks` | none | none | 5s | `error` string?, `tasks` list |
| `app/session-ask` | none | `session` required | 5s | `chat` object?, `messages` list |
| `app/session-context` | none | `session` required | 5s | `agents` list, `cwd` path, `harness` string?, `links` list, `monitors` list, `plan` plan?, `prs` list, `shells` list |
| `app/shortcuts` | none | `session` required | 5s | `shortcuts` list |
| `app/summary` | none | none | 5s | `harness_sessions` int, `sessions` int, `workspaces` int |
| `app/usage-panel` | none | none | 5s | `harnesses` list |
| `app/workspaces` | none | none | 5s | `workspaces` workspace_sessions |

### Package providers

A package declares providers in its `package.yml`; a widget names one `<package>/<command>`. `app/…` is the app's own. It runs on a machine or a workspace, never on your computer, and its answer is one JSON object, read like `parse: json`. Each `with` key becomes `--<key> <value>` after the command, keys sorted. Its `min_every` is at least 5s, and `returns` types are string, number, bool, list, object, with `?` for an optional field. Its widgets wait for approval when the package is third-party.

### Source kinds

| Kind | Minimum `every` | Waits for approval in a board | Fields besides `kind` |
| --- | --- | --- | --- |
| `provider` | the provider's | no | `every` every, required; `name` provider, required; `target` target; `timeout` duration, default `30s`, max 10m; `with` args |
| `command` | 5s | yes | `args` list; `every` every; `keep` int, default `200`, min 1, max 2000; `mode` enum, poll/stream, default `poll`; `parse` enum, text/lines/number/json/ansi, default `text`; `run` string; `script` path; `shell` bool, default `false`; `target` target, default `local`; `timeout` duration, default `30s`, max 10m |
| `url` | 5s | no | `every` every, required; `parse` enum, status/text/json, default `status`; `timeout` duration, default `30s`, max 10m; `url` url, required |
| `prompt` | 5m | yes | `every` every, default `manual`; `harness` enum, required, claude/codex; `permission_mode` enum-by-harness, claude: manual/dontAsk/plan/acceptEdits/auto/bypassPermissions, codex: read-only/workspace-write/danger-full-access/approve-for-me/dangerously-bypass-approvals-and-sandbox, dangerous: bypassPermissions/danger-full-access/dangerously-bypass-approvals-and-sandbox; `prompt` string, required; `target` target, default `local`; `timeout` duration, default `5m`, max 10m |
| `session` | 2s | yes | `every` every, required; `session` string, required; `target` target, default `local` |
| `none` | never runs | when its view runs commands | none |

### Views

| View | Draws | Drawn in | Fields besides `kind` |
| --- | --- | --- | --- |
| `app.agent-approvals` | `app/agent-approvals` | canvas; grows with its content | none |
| `app.agent-sessions` | `app/agent-sessions` | canvas; grows with its content | none |
| `app.agent-usage-summary` | `app/agent-usage-summary` | canvas | none |
| `app.ask` | `app/session-ask` | stack; grows with its content | none |
| `app.brand` | `app/brand` | slot | none |
| `app.clock` | `app/clock` | canvas, stack, tabs | none |
| `app.harness-usage` | `app/harness-usage` | canvas, stack, tabs; grows with its content | none |
| `app.links` | `app/session-context` | stack; grows with its content | none |
| `app.machines` | `app/machines` | canvas, stack, tabs; grows with its content | none |
| `app.monitors` | `app/session-context` | stack; grows with its content | none |
| `app.publish-port` | `app/publish-port` | stack; grows with its content | none |
| `app.pull-request-checks` | `app/pull-request-checks` | canvas; grows with its content | none |
| `app.pull-requests` | `app/session-context` | stack; grows with its content | none |
| `app.pull-requests-panel` | `app/pull-requests-panel` | canvas, stack, tabs | none |
| `app.quick-prompt` | `app/quick-prompt` | canvas | none |
| `app.scheduled-tasks` | `app/scheduled-tasks` | canvas; grows with its content | none |
| `app.shells` | `app/session-context` | stack; grows with its content | none |
| `app.shortcuts` | `app/shortcuts` | stack; grows with its content | none |
| `app.sub-agents` | `app/session-context` | stack; grows with its content | none |
| `app.summary` | `app/summary` | canvas, stack, tabs; grows with its content | none |
| `app.todo` | `app/session-context` | stack; grows with its content | none |
| `app.usage-panel` | `app/usage-panel` | tabs | none |
| `app.workspaces` | `app/workspaces` | stack; grows with its content | none |
| `button` | `kind:command` | canvas, stack, tabs | `hold` bool, default `false`; `icon` string; `label` string |
| `buttons` | `kind:none` | canvas, stack, tabs | `buttons` list, required, min 1, max 12 (`args` list; `hold` bool, default `false`; `icon` string; `label` string, required; `run` string, required; `shell` bool, default `false`; `target` target, default `local`; `timeout` duration, default `30s`, max 10m); `columns` int, min 1, max 6 |
| `gauge` | `number`, `json` | canvas, stack, tabs | `crit` number; `max` number, default `100`; `min` number, default `0`; `unit` string; `value` template; `warn` number |
| `grid` | `json` | canvas, stack, tabs | `items` template; `name` template, default `{{item.name}}`; `ok` rule; `state` template, default `{{item.state}}`; `warn` rule |
| `heatmap` | `json` | canvas, stack, tabs | `date` template, default `{{item.date}}`; `format` enum, plain/percent/bytes/duration, default `plain`; `items` template; `unit` string; `value` template, default `{{item.value}}` |
| `launcher` | `kind:none` | canvas, stack, tabs | `icon` string; `label` string; `session` string; `url` url; `workspace` string |
| `list` | `lines`, `json` | canvas, stack, tabs; grows with its content | `item` object (`link` template; `status` template; `subtitle` template; `title` template, default `{{item}}`) |
| `log` | `text`, `lines`, `ansi` | canvas, stack, tabs | `ignore_case` bool, default `false`; `pattern` string; `tail` int, default `200`, min 1, max 2000 |
| `markdown` | `text` | canvas, stack, tabs; grows with its content | none |
| `number` | `number`, `json`, `app/open-pull-requests` | any layout; grows with its content | `format` enum, plain/percent/bytes/duration, default `plain`; `hide_zero` bool, default `false`; `unit` string; `value` template |
| `painel.action-tile` | `kind:command` | canvas, stack, tabs | `hold` bool, default `false`; `icon` string; `label` string |
| `painel.arc-gauge` | `number`, `json` | canvas, stack, tabs | `crit` number; `max` number, default `100`; `min` number, default `0`; `unit` string; `value` template; `warn` number |
| `painel.area-trend` | `number`, `json` | canvas, stack, tabs | `format` enum, plain/percent/bytes/duration, default `plain`; `range` enum, 1h/24h/7d, default `1h`; `unit` string; `value` template |
| `painel.band` | `number`, `json` | canvas, stack, tabs | `format` enum, plain/percent/bytes/duration, default `plain`; `range` enum, 1h/24h/7d, default `1h`; `unit` string; `value` template |
| `painel.bar-series` | `number`, `json` | canvas, stack, tabs | `format` enum, plain/percent/bytes/duration, default `plain`; `range` enum, 1h/24h/7d, default `1h`; `unit` string; `value` template |
| `painel.breakdown` | `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `items` template; `limit` int, default `5`, min 1, max 50; `max` number; `name` template, default `{{item.name}}`; `sort` enum, desc/asc/none, default `desc`; `unit` string; `value` template, required; `warn` number |
| `painel.brush` | `number`, `json` | canvas, stack, tabs | `format` enum, plain/percent/bytes/duration, default `plain`; `range` enum, 1h/24h/7d, default `1h`; `unit` string; `value` template |
| `painel.columns` | `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `items` template; `labels` template; `limit` int, default `5`, min 1, max 50; `max` number; `name` template, default `{{item.name}}`; `sort` enum, desc/asc/none, default `desc`; `unit` string; `value` template, required; `warn` number |
| `painel.curve` | `number`, `json` | canvas, stack, tabs | `format` enum, plain/percent/bytes/duration, default `plain`; `range` enum, 1h/24h/7d, default `1h`; `unit` string; `value` template |
| `painel.day-columns` | `json` | canvas, stack, tabs | `date` template, default `{{item.date}}`; `format` enum, plain/percent/bytes/duration, default `plain`; `items` template; `unit` string; `value` template, default `{{item.value}}` |
| `painel.delta-card` | `number`, `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `good` enum, up/down/none, default `up`; `icon` string; `unit` string; `value` template; `warn` number; `window` duration, default `1h`, min 1m, max 24h |
| `painel.donut` | `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `items` template; `limit` int, default `5`, min 1, max 50; `max` number; `name` template, default `{{item.name}}`; `sort` enum, desc/asc/none, default `desc`; `unit` string; `value` template, required; `warn` number |
| `painel.event-list` | `json` | canvas, stack, tabs | `detail` template; `items` template; `name` template, default `{{item.name}}`; `ok` rule; `state` template, default `{{item.state}}`; `time` template; `warn` rule |
| `painel.hbars` | `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `items` template; `limit` int, default `5`, min 1, max 50; `max` number; `name` template, default `{{item.name}}`; `sort` enum, desc/asc/none, default `desc`; `unit` string; `value` template, required; `warn` number |
| `painel.lines` | `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `items` template; `labels` template; `limit` int, default `5`, min 1, max 50; `max` number; `name` template, default `{{item.name}}`; `sort` enum, desc/asc/none, default `desc`; `unit` string; `value` template, required; `warn` number |
| `painel.meter` | `number`, `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `goal` amount, default `100`; `unit` string; `value` template; `warn` number |
| `painel.metric-card` | `number`, `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `good` enum, up/down/none, default `up`; `icon` string; `unit` string; `value` template; `warn` number; `window` duration, default `1h`, min 1m, max 24h |
| `painel.numeric-table` | `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `items` template; `limit` int, default `5`, min 1, max 50; `max` number; `name` template, default `{{item.name}}`; `sort` enum, desc/asc/none, default `desc`; `unit` string; `value` template, required; `warn` number |
| `painel.pipeline-list` | `json` | canvas, stack, tabs | `detail` template; `items` template; `name` template, default `{{item.name}}`; `ok` rule; `state` template, default `{{item.state}}`; `time` template; `warn` rule |
| `painel.provider-card` | `status`, `number`, `json`, `text` | canvas, stack, tabs | `icon` string; `ok` rule; `slices` int, default `48`, min 4, max 120; `value` template; `warn` rule; `window` duration, default `24h`, min 10m, max 168h |
| `painel.range-trend` | `number`, `json` | canvas, stack, tabs | `format` enum, plain/percent/bytes/duration, default `plain`; `range` enum, 1h/24h/7d, default `1h`; `unit` string; `value` template |
| `painel.ring` | `number`, `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `goal` amount, default `100`; `unit` string; `value` template; `warn` number |
| `painel.ring-stats` | `number`, `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `goal` amount, default `100`; `unit` string; `value` template; `warn` number |
| `painel.rings` | `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `items` template; `limit` int, default `5`, min 1, max 50; `max` number; `name` template, default `{{item.name}}`; `sort` enum, desc/asc/none, default `desc`; `unit` string; `value` template, required; `warn` number |
| `painel.spark-table` | `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `items` template; `limit` int, default `5`, min 1, max 50; `max` number; `name` template, default `{{item.name}}`; `sort` enum, desc/asc/none, default `desc`; `unit` string; `value` template, required; `warn` number |
| `painel.status-header` | `json` | canvas, stack, tabs | `items` template; `name` template, default `{{item.name}}`; `ok` rule; `state` template, default `{{item.state}}`; `warn` rule |
| `painel.status-spark` | `number`, `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `good` enum, up/down/none, default `up`; `unit` string; `value` template; `warn` number; `window` duration, default `1h`, min 1m, max 24h |
| `painel.stream` | `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `items` template; `labels` template; `limit` int, default `5`, min 1, max 50; `max` number; `name` template, default `{{item.name}}`; `sort` enum, desc/asc/none, default `desc`; `unit` string; `value` template, required; `warn` number |
| `painel.timeline-strip` | `status`, `number`, `json`, `text` | canvas, stack, tabs | `ok` rule; `slices` int, default `48`, min 4, max 120; `value` template; `warn` rule; `window` duration, default `24h`, min 10m, max 168h |
| `painel.toggle-tile` | `text`, `number`, `json` | canvas, stack, tabs | `icon` string; `is_on` rule; `label` string; `turn_off` object, required (`args` list; `run` string, required; `shell` bool, default `false`; `target` target, default `local`; `timeout` duration, default `30s`, max 10m); `turn_on` object, required (`args` list; `run` string, required; `shell` bool, default `false`; `target` target, default `local`; `timeout` duration, default `30s`, max 10m); `value` template |
| `painel.uptime-row` | `status`, `number`, `json`, `text` | canvas, stack, tabs | `ok` rule; `slices` int, default `48`, min 4, max 120; `value` template; `warn` rule; `window` duration, default `24h`, min 10m, max 168h |
| `progress` | `number`, `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `goal` amount, default `100`; `unit` string; `value` template; `warn` number |
| `select` | `text`, `number`, `json` | canvas, stack, tabs | `icon` string; `label` string; `options` list, required, min 2, max 12 (`args` list; `label` string, required; `run` string, required; `shell` bool, default `false`; `target` target, default `local`; `timeout` duration, default `30s`, max 10m; `value` string); `value` template |
| `slider` | `text`, `number`, `json` | canvas, stack, tabs | `icon` string; `label` string; `max` number, default `100`; `min` number, default `0`; `set` object, required (`args` list; `run` string, required; `shell` bool, default `false`; `target` target, default `local`; `timeout` duration, default `30s`, max 10m); `step` number, default `1`; `unit` string; `value` template |
| `sparkline` | `number`, `json` | canvas, stack, tabs | `max` number; `unit` string; `value` template |
| `stat` | `number`, `json` | canvas, stack, tabs | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `good` enum, up/down/none, default `up`; `unit` string; `value` template; `warn` number; `window` duration, default `1h`, min 1m, max 24h |
| `status` | `status`, `number`, `json`, `text` | any layout; grows with its content | `ok` rule; `value` template; `warn` rule |
| `terminal` | `ansi`, `text`, `kind:session` | canvas, stack, tabs | `tail` int, min 1, max 2000 |
| `text` | `text`, `lines`, `ansi` | any layout; grows with its content | `tail` int, min 1, max 2000; `wrap` bool, default `true` |
| `timeseries` | `number`, `json` | canvas, stack, tabs | `format` enum, plain/percent/bytes/duration, default `plain`; `range` enum, 1h/24h/7d, default `1h`; `unit` string; `value` template |
| `toggle` | `text`, `number`, `json` | canvas, stack, tabs | `icon` string; `is_on` rule; `label` string; `turn_off` object, required (`args` list; `run` string, required; `shell` bool, default `false`; `target` target, default `local`; `timeout` duration, default `30s`, max 10m); `turn_on` object, required (`args` list; `run` string, required; `shell` bool, default `false`; `target` target, default `local`; `timeout` duration, default `30s`, max 10m); `value` template |
| `top` | `json` | canvas, stack, tabs; grows with its content | `crit` number; `format` enum, plain/percent/bytes/duration, default `plain`; `items` template; `limit` int, default `5`, min 1, max 50; `max` number; `name` template, default `{{item.name}}`; `sort` enum, desc/asc/none, default `desc`; `unit` string; `value` template, required; `warn` number |
| `uptime` | `status`, `number`, `json`, `text` | canvas, stack, tabs; grows with its content | `ok` rule; `slices` int, default `48`, min 4, max 120; `value` template; `warn` rule; `window` duration, default `24h`, min 10m, max 168h |
| `web` | `kind:url` | canvas, stack, tabs | `border` bool, default `true`; `zoom` number, default `1`, min 0.5, max 2 |

<!-- generated from the engine contract by `make widget-format`: end -->

## The rules, and what each one says

| Rule | The message |
| --- | --- |
| `format` is not 1 | `format 2, and this CLI reads widget format 1` |
| `requires.engine` missing | `every widget needs requires.engine, for example ">= 1.0"` |
| `requires.engine` unreadable | `requires.engine "X": write it as ">= 1.0", "> 1.0" or "= 1.0"` |
| a newer engine is required | ``requires engine >= 1.10, and this CLI implements engine 1.9: update with `devmachine update` `` |
| an unknown top-level field | `unknown field "X"` |
| `name` malformed or not the folder | `name is "X" but the folder is "Y": a widget is found by its folder` |
| `summary` missing | `every widget needs a one-line summary` |
| `fits` empty or unknown | `fits "X": the layouts are canvas, stack, slot, tabs` |
| `sizes` empty or unknown | `size "X": the presets are small, medium, tall, large, wide` |
| `default_size` not in `sizes` | `default_size "X" is not one of sizes` |
| `places` unknown | `places "X": the surfaces are context-sidebar, home, menubar, menubar-panel, sidebar` |
| `places` names an area it does not fit | `places "sidebar": the widget does not fit that area, so the app would never place it there` |
| `fits` names a layout its view is not drawn in | `fits canvas, and the app.todo view is drawn only in stack` |
| a provider's context not declared | `source.name app/session-context needs context.session: declare context: {session: required}` |
| `context` key no surface gives | `context key "X" is not given by any surface` |
| `context` value other than required/optional | `context key "X" is "Y": write required or optional` |
| input type unknown, or default of the wrong type | `input "X" has type "Y": the types are string, number, boolean, choice`, `input "X" is a string, and its default 3 is not` |
| a choice without `from`, or an unknown one | `input "X" is a choice, and needs from: one of harnesses, machines, workspaces`, `input "X" takes its options from "Y", which is not a source: the sources are harnesses, machines, workspaces` |
| `many` neither true nor false | `input "X": many is maybe: write true or false` |
| a choice's default of the wrong shape | `input "X" is a list of choices, and its default main is not: write [a, b], or [] for all`, `input "X" is one choice, and its default [main] is not a name` |
| `from` or `many` on another type | `input "X" is a string: from and many belong to a choice` |
| a view, the `none` source kind or `border` from engine 1.9 with an engine that allows 1.8 | `a widget with the button view needs requires.engine ">= 1.9": an app on engine 1.8 does not know it`, `a widget with source kind none needs …`, `a widget with view.border needs …` |
| a choice input on an engine below 1.5 | `a widget with a choice input needs requires.engine ">= 1.5": an app on engine 1.4 cannot show its choices` |
| a board's `with` of the wrong shape for a choice | `machines: input "machines" takes a list of names, written [a, b], and main is not one`, `usage: input "harness" takes one name, and [claude, codex] is not one` |
| an empty `title` on an entry | `usage: title is empty: write one, or take the key off to show the widget's own` |
| an `every` on an entry that its source does not take | `usage: every 1s is below claude-code/usage's minimum of 5s`, `usage: every "often" is not a duration: …`, `usage: every manual: claude-code/usage reads a provider, which runs on a schedule: …`, `tail: a stream runs while the widget is on screen, so it takes no every`, `ask: permission_mode bypassPermissions runs without any check, so it runs only when you press refresh: write every: manual` |
| an `every` on a widget written in the board | `disk: a widget written in the board sets how often in source.every, not every` |
| template names something undeclared | `template {{inputs.X}} in source.with.Y needs inputs.X` |
| `source.kind` unknown | `source.kind "X": engine 1.9 knows provider, command, url, prompt, session, none` |
| a key of another kind | `source.url is not a field of a command source: it takes …` |
| no `run`/`script`, or both | `a command source needs run or script`, `a command source has run or script, not both` |
| `run` with spaces and no `shell: true` | `source.run "df -h /" has spaces: put each argument in source.args, or set shell: true …` |
| a template in a `shell: true` line | `source.run is a shell line, so it cannot hold {{inputs.x}}: read it as "$DM_INPUT_X" instead` |
| `args` with `shell: true` | `a shell line takes no source.args: write the words in source.run, and read values as $DM_INPUT_<NAME>` |
| a template in `run` without a shell | `source.run cannot hold {{inputs.x}}: a value must not pick the program — name the program in run, and put the value in source.args` |
| `run` starting with `-` or holding `=`, no `shell: true` | `source.run "-df" starts with -: …`, `source.run "LANG=C" has =: …` |
| `script` outside the package, or not runnable | `source.script "X": a package widget names a file inside its package …`, `… is not executable: run chmod +x on it` |
| `every` missing, unreadable or too short | `a command source needs source.every …`, `source.every 1s is below the command minimum of 5s` |
| `timeout` above 10m | `source.timeout 11m is above the 10m maximum` |
| stream with `every`, `timeout` or a whole-output parse | `a stream runs while the widget is on screen: remove source.every` |
| `keep` without a stream, or out of 1–2000 | `source.keep only applies to mode: stream` |
| `target` malformed | `source.target "X": write local, {machine: <name>} or {workspace: <name>}` |
| `parse`, `mode` or `harness` unknown | `source.parse "yaml": a command source takes text, lines, number, json, ansi` |
| a `permission_mode` its coding agent does not have | `source.permission_mode "yolo": a claude prompt takes manual, dontAsk, plan, acceptEdits, auto, bypassPermissions` |
| a mode with no checks on a timer | `permission_mode bypassPermissions runs without any check, so it runs only when you press refresh: write every: manual` |
| `permission_mode` with an engine that allows 1.5 | `a widget with source.permission_mode needs requires.engine ">= 1.6": an app on engine 1.5 cannot run its prompt in that mode` |
| `url` not a full address | `source.url "X": write a full address starting with https:// or http://` |
| view does not draw the source | `view.kind "gauge" takes number, json, and this command source gives text` |
| `source.name` unknown | `source.name "X" is not a provider engine 1.9 knows` |
| `source.with` wrong | `source.with.X is not an argument of P`, `source.with.X is required by P` |
| an app provider with target or timeout | `source.target: app/clock is the app's own data, so it takes no target` |
| `source.every` missing, unreadable or too short | `source.every 1s is below the P minimum of 5s` |
| a package widget reading another package's provider | `source.name claude-code/usage: a package widget reads only its own package's providers, written devmachine-app/<command>` |
| a provider the package does not declare | `source.name devmachine-app/context: devmachine-app has no provider context; its providers: stats` |
| a package provider with no target, or `local` | `source.name devmachine-app/stats: a package provider runs on a machine or workspace: write source.target: {machine: <name>} or {workspace: <name>}` |
| `every` below the provider's `min_every` | `source.every 5s is below the devmachine-app/stats minimum of 10s` |
| a `with` key that is not lower case | `source.with.Path: devmachine-app/stats gets it as --Path, so write the key in lower case …` |
| a package provider with an engine that allows 1.2 | `a widget reading a package provider needs requires.engine ">= 1.3": an app on engine 1.2 cannot run it` |
| a widget outside any package reading a package provider | `source.name devmachine-app/stats: only a widget in a package, or one written in a board, reads a package provider` |
| `view.kind` unknown, or draws another provider | `view.kind "app.clock" draws app/clock, not P` |
| a view key that view does not take | `view.colour is not a field of the gauge view: it takes kind, …` |
| JSON without `value`, or `value` without JSON | `view.value picks what to show out of the JSON …`, `view.value only applies when source.parse is json` |
| a number field that is not a number or out of range | `view.warn is high, and it has to be a number`, `view.zoom 3 is above 2` |
| `gauge` `max` not above `min` | `view.max 0 must be above view.min 0` |
| `tail` out of 1–2000 | `view.tail 5000 is outside 1 to 2000 lines` |
| `format` unknown | `view.format "hex": the number view takes plain, percent, bytes, duration` |
| a status rule that does not read | `view.ok fine is not a rule: write it like "< 300" or '== "ok"'` |
| a status rule comparing text by size | `view.ok "< 300" compares by size, and this url source gives text: use == or !=` |
| `{{item.x}}` on lines, or an unknown item key | `template {{item.name}} in view.item.title reads a field, and only JSON items have fields` |
| `web` with `source.parse` | `the web view loads the page itself: remove source.parse` |
| a board widget with no `title`, `source` or `view` | `disk: a widget written in the board needs a title` |
| a 4th widget in the menu bar | `the menubar holds 3 widgets: take one off` |
| `frame`, `size`, `minimized`, `collapsed` or `z` in the menu bar | `brand: a widget in the menu bar has no size: it is one line of text` |
| a view the menu bar does not draw | `usage: the app.harness-usage view cannot be drawn in the menu bar` |
| `frame`, `z`, `minimized` or `collapsed` on a tab | `usage-panel: a tab in the menu bar popover has no frame; its place is its position in the list` |
| `size` on a tab (a warning, not a problem) | `usage-panel: size is ignored in the menu bar popover: a tab fills it` |
| a board widget with `with` or `{{inputs.x}}` | `disk: a widget written in the board has no inputs, so it takes no with` |
| a board widget's `script` not absolute | `disk: source.script "bin/df": a widget written in a board names an absolute path on the target` |
| a board widget's target is not in `config.yml` (checked by `widgets validate` only) | `disk: source.target names machine "X", which config.yml does not have` |
| a sidebar widget with `frame` or `z` | `todo: a widget in a sidebar has no frame; its place is its position in the list` |
| a sidebar widget with `minimized` | `usage: a widget in a sidebar folds with collapsed: true, not minimized` |
| a Home widget with `collapsed` | `clock: a widget on a canvas folds with minimized: true, not collapsed` |
| `size: auto` on a view that does not grow, in a sidebar or on Home | `clock: size auto follows the content, and the app.clock view does not grow: use small, medium` |
| a Home `size` that is not a preset, `custom` or `auto` | `clock: size "huge" is a preset (small, medium, tall, large, wide), custom or auto` |
| a Home `frame` with no `h` and a `size` other than `auto` | `clock: frame needs h unless size is auto` |
| a Home `frame` narrower than the smallest preset width of a view that grows | `usage: frame width 100 is narrower than claude-code/usage's minimum of 160` (a widget written in the board: `disk: frame width 100 is narrower than its minimum of 320`) |
| a Home `h` of zero on a view that grows | `usage: frame h must be above zero` |
| a Home `frame` smaller than the smallest preset of a view that does not grow | `clock: frame 100x160 is smaller than devmachine-app/clock's minimum of 160x160` |
| a sidebar size that is neither auto nor a preset it takes | `todo: size "custom" in a sidebar is auto or one of medium, large` |
| `size: auto` on a widget written in a sidebar board with no view | `notes: size auto follows the content, and a widget with no view does not grow: use small, medium, tall, large, wide` |
| a board widget whose `fits` lacks the area's layout | `todo: devmachine-app/clock does not fit the context-sidebar area: its fits has no stack` |
| a board widget that requires context the area lacks | `todo: devmachine-app/todo needs context.session, which the sidebar area does not give` |
| a `single` widget twice on one board | `workspaces-2: devmachine-app/workspaces goes on a board once, and workspaces already has it` |
| a widget written in a board whose provider needs context the area lacks | `keys: source.name app/shortcuts needs context.session, which this board's area does not give` |
| a widget written in a board whose view is drawn only in a stack, on Home | `port: the app.publish-port view is drawn only in stack, and this board's area is laid out as canvas` |

A choice that names a machine or workspace your `config.yml` does not
have, or a coding agent the engine does not know, is a warning (`warning: …`),
never a problem: see [choosing and editing a
widget](../how-it-works/choosing-and-editing-a-widget.md).

`devmachine widgets validate` and `devmachine packages validate` report
every problem at once, with the file and line.
