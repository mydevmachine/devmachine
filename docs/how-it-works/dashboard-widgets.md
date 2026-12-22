# Dashboard widgets

A `number` widget shows a number. A dashboard widget shows what you wanted
to know about it: did it move, how far is it from the limit, was it up all
day. Each one is still a `source` and a `view`, written in a board or
shipped in a package. Only the view is new, so anything that can feed a
`number` can feed these: a command here or on a machine, an address, a
package's own command.

## Where the past comes from

A stat card compares the value now with an older one, and something has to
remember the older one.

- **The app remembers, not the source.** A command that prints the memory
  in use knows nothing about an hour ago, and a widget should not need a
  database to draw a trend. So the app writes down what each run answered,
  in its own folder, one small file per widget.
- **Only while the widget is on screen.** A widget runs only while you can
  see it: not on a Home page you are not looking at, not while it is
  minimized, not while the app is closed. Nothing runs, so nothing is
  written, and the past has a gap there. The gap is never filled in
  afterwards. A stat card is honest about it: its change names the real
  age of the older value ("in 12m"), not the window you asked for.
- **It is bounded.** A widget keeps 120 points however long it runs. A
  stat card keeps one point for each hundredth of its window, the last value
  that arrived in that slice of time, so the 120 points always reach back
  the whole window whether the widget polls every 5 seconds or every 5
  minutes. That is also why its window stops at 24 hours.
- **It belongs to the widget's place.** The file is named after the board
  and the widget's `id`, and each Home page keeps its own. Rename the `id`
  and the widget starts a new past.

If you need a past that has no gaps, keep it where the number comes from
and let the source print the change itself.

## A stat card

```yaml
- id: memory
  title: Memory in use
  source: {kind: command, run: memory-used, every: 30s, parse: number}
  view: {kind: stat, format: bytes, window: 1h, good: down}
  frame: {x: 24, y: 24, w: 320, h: 160}
  size: medium
```

- **Why `good` is a field.** An arrow pointing up is good news for
  requests served and bad news for memory in use. The app cannot tell
  which, so the view says: `good: up` (the default), `good: down`, or
  `good: none` for a number that is neither, such as a temperature
  outside.
- **Why a change from 0 has no percent.** Going from 0 to 4 is not a rise
  of any percent. The card shows the amount alone.
- **Why it says "Collecting history…".** With one value there is nothing
  to compare. The card says so instead of drawing a change of zero, which
  would read as "nothing moved".
- **Why it does not grow with its content.** Its chart has no natural
  height: it takes what the frame gives it. So a stat card takes a size or
  a frame like a gauge does, never `size: auto`. A short frame drops the
  chart first, then puts the change beside the number.

## A progress ring

```yaml
view: {kind: progress, value: "{{json.used}}", goal: "{{json.total}}", format: bytes, warn: 80, crit: 95}
```

A gauge shows where a value sits between a minimum and a maximum you wrote
down. A progress ring shows how much of a goal is done, and the goal is
often not known when the widget is written: the size of a disk, today's
target.

- **Why `goal` takes a number or a template.** `goal: 10000` is a fixed
  target. `goal: "{{json.total}}"` reads it from the same answer the value
  comes from, so one command gives both and the two never disagree. It is
  one field because it is one thing; the template form needs `parse:
  json`.
- **Why the thresholds are percents here.** `warn: 80` on a ring means
  "80% of the goal", whatever the goal is. Thresholds in the value's own
  unit would have to be rewritten for every disk size.
- **Why past the goal still counts.** 12 km of an 8 km goal is 150%, and
  hiding that would hide the good news. The ring cannot be more than full,
  so it stays full and the number says the rest.
- **Why a goal of 0 draws "–".** There is no percent of nothing. The ring
  stays empty instead of showing an error for what is usually a source
  that has not counted anything yet.

## An uptime bar

```yaml
source: {kind: url, url: "https://example.com/health", every: 60s}
view: {kind: uptime, ok: "< 300", warn: "< 500", window: 24h, slices: 48}
```

A `status` widget says whether something is up now. An uptime bar says how
often it was, and when it was not.

- **Why it is the same history, not a second one.** The app already keeps
  a bounded past per widget for the sparkline. An uptime bar uses that
  file with one difference: a point does not hold one check, it holds
  every check of one slice of time, as three counts: how many, how many
  warnings, how many down. So 48 slices are 48 points whether the source
  runs every 5 seconds or every 5 minutes, and a week at 120 slices still
  fits in the same 120 points.
- **Why a failed run is "down".** If the address does not answer, the
  command times out or exits with an error, nothing showed that the thing
  was up. Counting that check as missing would turn every outage into a
  gap, which is the one thing the bar is for.
- **Why a slice with no check is faint, not green.** The app only checks
  while the widget is on screen. A slice from a night with the laptop
  closed holds no check, and the bar does not guess: it is drawn faint, it
  is left out of the percent, and the bar names how far back its checks
  reach. If you need a record with no gaps, something that is always on
  has to keep it, and the widget can read its answer instead.
- **Why the percent counts checks.** One failed check in a slice of thirty
  minutes turns the slice amber, but the service was not down for thirty
  minutes. The percent is "checks that were not down, out of all checks",
  so it stays fair at any slice size.
- **Why it is cut, never rounded.** 99.97% rounded reads 100%, and 100%
  should mean that nothing failed.
- **Why slices follow the clock.** With 48 slices over a day, a slice is
  00:00 to 00:30, then 00:30 to 01:00. The last slice is the one that is
  still filling. That keeps a stored point and a drawn slice the same
  thing, so the bar does not shimmer as time passes.
- **Why it takes `size: auto`.** A strip has a natural height. The bar is
  as tall as its percent and its strip, and wider frames only make the
  slices wider.

## A status grid

```yaml
view: {kind: grid, items: "{{json.services}}", name: "{{item.name}}", state: "{{item.state}}"}
```

A `list` draws one row per item and runs out of room after a dozen. A grid
is for when you have forty services and only want to know which ones are
not green.

- **Why the frame decides the cells, and the grid does not grow.** A wall
  of cells has no natural size: forty cells can be one long row or a
  square block. So the grid takes the frame you give it and fills it with
  the largest cells that fit. Wide cells carry their name; small ones are
  plain squares.
- **Why a press shows the name.** Home also runs on a touch display, where
  nothing can be hovered. A press on a cell puts its name and state where
  the counts are, and a second press puts the counts back.
- **Why there is a `+N` and not a scroll bar.** A dashboard is read from
  across the room. When a frame cannot hold every item, the grid draws
  what fits and counts the rest; the counts above still cover every item,
  so a red one you cannot see is still in the number.
- **Why an item with no state is down.** The grid shows what the answer
  says. An item that says nothing about its state has not said it is up.

## A top list

```yaml
view: {kind: top, name: "{{item.command}}", value: "{{item.cpu}}", unit: "%", limit: 5}
```

- **Why the app sorts, and not the command.** `ps` can sort, most answers
  cannot, and a widget that needs `sort | head` needs a shell line. With
  `sort` and `limit` in the view, the source can stay a plain program that
  prints what it has.
- **Why `value` is written `{{item.cpu}}` here.** In every other view
  `value` picks one number out of the whole answer, so it is a
  `{{json.path}}`. A top list has one number per item, so its `value` is
  filled once per item, like a list item's title.
- **Why a value that is not a number is left out.** Drawing it as 0 would
  put it at the bottom of the list as if it had been measured. An item
  without a number is not in the ranking at all.
- **Why the bar is a share of the largest row.** Without a `max` the app
  does not know what "full" is, so the longest bar is the largest item and
  the others compare against it. Set `max: 100` for percents, and a bar is
  then the same length on every run.
- **Why it grows.** It is a list: five rows are five rows tall. Give it
  `size: auto` and it takes what its rows need; in a fixed frame it draws
  the rows that fit and counts the rest.

## A time series

```yaml
view: {kind: timeseries, value: "{{json.p95}}", unit: ms, range: 24h}
```

A stat card answers "did it move". A time series answers "how did it get
here": one value as a line, with a range you pick on the widget.

- **Why three fixed ranges and not a `window`.** The past is the app's,
  and it is bounded. Three ranges are three layers the app can keep at a
  fixed size, so any of them is there when you switch to it. A free
  window would mean either keeping every value or having nothing to show
  for the window you just picked.
- **How much is kept.** At most 120 points for each range: one per 30
  seconds for the last hour, one per 12 minutes for the last 24 hours, one
  per 84 minutes for the last 7 days. That is 360 points for a widget,
  however often it polls and however long it runs.
- **What a point is.** The last value read in its slice of time. A spike
  that came and went inside one 84 minute slice is not in the week's line.
  The lowest and highest values written beside the chart are those of the
  points drawn, for the same reason.
- **It only records while you can see it**, like every widget with a
  past. Nothing runs on a Home page you are not looking at, so nothing is
  written, and the line goes straight from the last point before the gap
  to the first after it. A week of history means a week with the widget on
  screen.
- **Why the range you pick is not saved in the board.** `range` is where
  the chart opens. The picker is for looking; switching it does not
  rewrite a file that an agent or the CLI may be editing.
- **A file written before this view still reads.** The layers are a new
  key beside the points a sparkline keeps; a file without it is a history
  that has no layers yet.

## A heatmap

```yaml
view: {kind: heatmap, date: "{{item.day}}", value: "{{item.commits}}"}
```

One cell per day, darker the more happened: commits, deploys, failed
logins.

- **Why this past comes from the source.** A time series is a value the
  app saw; a heatmap is months of days, and the app was not watching for
  months. The thing that knows how many commits landed on a day in March
  is the repository. So a heatmap keeps no history: it draws the list it
  is handed, every time.
- **Why a day is taken as written and a time is not.** `2026-03-01` names
  a day, and moving it by a time zone could only make it wrong. A time
  names a moment, and "Tuesday at 9" means Tuesday at 9 where you are.
- **Why an item with no value counts as 1.** A list of times, one per
  event, is the most common thing a command can print. Asking it to add a
  `value: 1` to each line would be ceremony.
- **Why a value that is not a number is left out and counted.** Drawing
  it as 0 would show a quiet day that was not quiet. The widget says how
  many items it could not use.
- **Why the hours appear only in a wide frame.** Twenty-four columns need
  room to be told apart. In a narrow frame the same items are added up by
  day. It also needs items that carry a time: a list of plain days has no
  hours to show.
- **Why the scale is the data's own.** The darkest cell is the highest
  value on screen and the legend says what that is. A fixed scale would be
  all dark for one repository and all faint for another.
- **A cell is small, the target is not.** A press anywhere on the cells
  picks the one under it, and a finger slid across them reads one after
  the other. The value is never something only a hovering pointer shows.

## A log with a pattern

```yaml
view: {kind: log, pattern: "error|timeout", ignore_case: true, tail: 50}
```

A `text` view with `tail` shows the end of a log. A `log` view shows the
end of what you were looking for in it.

- **Why the filter is in the view and not in the command.** `grep` in the
  command works here and on a machine, and you can still write it. But
  then the widget cannot mark the match, cannot say "3 of 500 lines", and
  every change to the pattern is a change to what runs, which asks for
  approval again. A pattern in the view is how the output is drawn: it
  never asks.
- **Why `tail` counts after the pattern.** "The last 50 errors" is what
  you want from a log of thousands of lines. Cutting to 50 lines first
  and filtering those would often leave nothing.
- **Why the count is of everything the source gave.** The number above
  the lines is how many matched in the whole answer, so it moves when the
  log gets noisier, even while the lines on screen stay at `tail`.
- **Why a bad pattern is refused, not ignored.** A filter that fails
  open shows every line, and a filter that fails shut shows none; either
  way the widget would look like it works. The board says the pattern
  cannot be read.
- **Two engines, one pattern.** The CLI checks the pattern with Go's
  regular expressions and the app matches with the system's. Lookaheads
  and backreferences exist in one and not the other, so they are refused.
- **Colour is not the only mark.** A match is drawn heavier as well as
  tinted.

## Thresholds read in the order you write them

`warn` and `crit` colour the number amber and red. For a disk a high value
is the bad one; for a battery a low one is. Instead of a second pair of
fields, the order decides:

- `warn: 80, crit: 95`: amber from 80, red from 95.
- `warn: 30, crit: 10`: amber at 30 and below, red at 10 and below.

With only one of them, a high value is the bad one. With neither, nothing
is coloured: a number nobody judged stays in the text colour, never green.

Colour is never the only sign. The change carries an arrow, so it reads
the same on a display that shows no colour and to somebody who cannot tell
red from green.

## Drawn with PainelKit

Engine 1.10 added the `painel.*` views. Each draws what an older view
reads, its family, another way, and takes that view's fields, source and
history, so a widget switches between them by changing `view.kind` only.

| Family | PainelKit views |
|---|---|
| `stat` | `painel.delta-card`, `painel.metric-card`, `painel.status-spark` |
| `timeseries` | `painel.area-trend`, `painel.range-trend`, `painel.bar-series`, `painel.band`, `painel.brush`, `painel.curve` |
| `progress` | `painel.ring`, `painel.ring-stats`, `painel.meter` |
| `gauge` | `painel.arc-gauge` |
| `top` | `painel.hbars`, `painel.donut`, `painel.rings`, `painel.breakdown`, `painel.numeric-table`, `painel.lines`, `painel.stream`, `painel.columns`, `painel.spark-table` |
| `grid` | `painel.status-header`, `painel.event-list`, `painel.pipeline-list` |
| `uptime` | `painel.uptime-row`, `painel.provider-card`, `painel.timeline-strip` |
| `heatmap` | `painel.day-columns` |
| `button` | `painel.action-tile` |
| `toggle` | `painel.toggle-tile` |

A few take a field of their own:

- `painel.lines`, `painel.stream` and `painel.columns` draw one series per
  item: the item's value is a list of numbers, and `labels` names the
  points, like `"{{json.hours}}"`.
- `painel.event-list` and `painel.pipeline-list` add `detail` and `time`,
  read once per item like `name`, such as `"{{item.message}}"`.
- `painel.delta-card`, `painel.metric-card` and `painel.provider-card`
  take an `icon`, an SF Symbol name.

None of them grows: each draws in the frame it is given.

```yaml
- source: {kind: command, run: process-list, every: 30s, parse: json}
  view: {kind: painel.donut, items: "{{json.processes}}", name: "{{item.command}}", value: "{{item.cpu}}", limit: 6}
```

## Whole pages to start from

Each board below is one Home page. Save it as `boards/home/<name>.yml` in
your configuration folder, change the names to your own, and check it with
`devmachine widgets validate`. The examples use a machine called `main` and
a workspace called `acme`, with a project in `~/acme-web`.

A widget that runs a command waits for your **Allow** in the app. The ones
that read a web address, or that ship in a package, do not ask.

To open a page from the sidebar, one press away, make it a [board
app](../apps/board-apps.md): `devmachine apps add <name> --board` opens
the page `boards/home/<name>.yml`.

### A server at a glance

![A Home page with stat cards for load and memory, a disk ring, a load chart, a grid of services, an uptime bar, a log, a top list of containers, a toggle, a grid of buttons and a launcher](images/dashboard-server.svg)

```yaml
format: 1
surface: home
widgets:
  - id: load
    title: Load
    source: {kind: provider, name: devmachine-app/stats, target: {machine: main}, every: 30s}
    view: {kind: stat, value: "{{json.load.load1}}", window: 1h, good: down}
    frame: {x: 24, y: 24, w: 320, h: 160}
    size: medium
  - id: memory
    title: Memory
    source: {kind: provider, name: devmachine-app/stats, target: {machine: main}, every: 30s}
    view: {kind: stat, value: "{{json.memory.used_bytes}}", format: bytes, window: 1h, good: down}
    frame: {x: 360, y: 24, w: 320, h: 160}
    size: medium
  - id: disk
    title: Disk
    source: {kind: provider, name: devmachine-app/stats, target: {machine: main}, every: 5m}
    view: {kind: progress, value: "{{json.disk.used_percent}}", unit: "%", warn: 80, crit: 95}
    frame: {x: 696, y: 24, w: 320, h: 160}
    size: medium
  - id: load-over-time
    title: Load over time
    source: {kind: provider, name: devmachine-app/stats, target: {machine: main}, every: 30s}
    view: {kind: timeseries, value: "{{json.load.load1}}", range: 1h}
    frame: {x: 24, y: 200, w: 656, h: 240}
  - id: services
    title: Services
    source:
      kind: command
      run: >-
        cd ~/acme-web && docker compose ps --all --format json |
        jq -s '[.[] | {name: .Service, state: .State}]'
      shell: true
      target: {workspace: acme}
      every: 60s
      parse: json
    view: {kind: grid, ok: '== "running"', warn: '== "restarting"'}
    frame: {x: 696, y: 200, w: 320, h: 240}
  - id: containers
    title: Containers by CPU
    source: {kind: provider, name: devmachine-app/stats, target: {machine: main}, every: 30s}
    view: {kind: top, items: "{{json.docker.containers}}", value: "{{item.cpu_percent}}", unit: "%", limit: 5}
    frame: {x: 696, y: 456, w: 320}
    size: auto
  - id: site
    title: example.com
    source: {kind: url, url: "https://example.com/health", every: 60s}
    view: {kind: uptime, ok: "< 300", warn: "< 500", window: 24h, slices: 48}
    frame: {x: 24, y: 456, w: 656}
    size: auto
  - id: errors
    title: Errors and warnings
    source:
      kind: command
      run: cd ~/acme-web && docker compose logs --no-color --tail 500
      shell: true
      target: {workspace: acme}
      every: 30s
    view: {kind: log, pattern: "error|warn|timeout", ignore_case: true, tail: 50}
    frame: {x: 24, y: 560, w: 656, h: 240}
  - id: maintenance
    title: Maintenance mode
    source:
      kind: command
      run: test -f ~/acme-web/tmp/maintenance && echo on || echo off
      shell: true
      target: {workspace: acme}
      every: 30s
    view:
      kind: toggle
      icon: wrench.and.screwdriver.fill
      is_on: '== "on"'
      turn_on: {run: touch ~/acme-web/tmp/maintenance, shell: true, target: {workspace: acme}}
      turn_off: {run: rm -f ~/acme-web/tmp/maintenance, shell: true, target: {workspace: acme}}
    frame: {x: 696, y: 640, w: 320, h: 160}
    size: medium
  - id: open-site
    title: Open site
    source: {kind: none}
    view: {kind: launcher, icon: safari, url: "https://example.com"}
    frame: {x: 696, y: 816, w: 320, h: 160}
    size: medium
  - id: pad
    title: Actions
    source: {kind: none}
    view:
      kind: buttons
      columns: 3
      buttons:
        - {label: Restart web, icon: arrow.clockwise, run: cd ~/acme-web && docker compose restart web, shell: true, target: {workspace: acme}, hold: true}
        - {label: Deploy, icon: shippingbox, run: ~/acme-web/bin/deploy, target: {workspace: acme}, timeout: 10m}
        - {label: Back up, icon: externaldrive, run: ~/acme-web/bin/backup, target: {workspace: acme}, timeout: 10m}
    frame: {x: 24, y: 816, w: 656, h: 160}
```

- **Five widgets read one command.** `load`, `memory`, `disk`,
  `load-over-time` and `containers` all read `devmachine-app/stats`, the
  package's own command. It answers one JSON document and each view picks
  its value out of it. It needs the `devmachine-app` package on `main`.
- **`services` and `errors` run in the workspace.** They use the project's
  own `docker compose`, as the account that owns it.
- **`pad` makes you hold `Restart web`.** A stray press must not restart a
  site.

### One project

![A Home page for one project: pull request checks, agent sessions, an uptime bar, commits by day, the dev server's screen, test coverage, open issues, what changed today, a grid of buttons and a launcher](images/dashboard-project.svg)

```yaml
format: 1
surface: home
widgets:
  - id: checks
    type: devmachine-app/pull-request-checks
    frame: {x: 24, y: 24, w: 320}
    size: auto
  - id: sessions
    type: devmachine-app/agent-sessions
    frame: {x: 360, y: 24, w: 320}
    size: auto
  - id: staging
    title: staging.example.com
    source: {kind: url, url: "https://staging.example.com/up", every: 60s}
    view: {kind: uptime, ok: "< 300", warn: "< 500", window: 24h, slices: 48}
    frame: {x: 696, y: 24, w: 320}
    size: auto
  - id: commits
    title: Commits by day
    source:
      kind: command
      run: >-
        cd ~/acme-web && git log --since="90 days ago" --format=%cs |
        sort | uniq -c | jq -Rn '[inputs | split(" ") | map(select(. != "")) |
        {date: .[1], value: (.[0] | tonumber)}]'
      shell: true
      target: {workspace: acme}
      every: 10m
      parse: json
    view: {kind: heatmap, unit: commits}
    frame: {x: 24, y: 344, w: 320, h: 160}
    size: medium
  - id: dev-server
    title: Dev server
    source: {kind: session, target: {workspace: acme}, session: dev, every: 2s}
    view: {kind: terminal, tail: 40}
    frame: {x: 360, y: 344, w: 320, h: 160}
    size: medium
  - id: coverage
    title: Test coverage
    source:
      kind: command
      run: jq .total.lines.pct ~/acme-web/coverage/coverage-summary.json
      shell: true
      target: {workspace: acme}
      every: 5m
      parse: number
    view: {kind: progress, goal: 90, unit: "%"}
    frame: {x: 696, y: 128, w: 320, h: 160}
    size: medium
  - id: issues
    title: Open issues
    source:
      kind: command
      run: cd ~/acme-web && gh issue list --limit 6 --json number,title,url,labels
      shell: true
      target: {workspace: acme}
      every: 5m
      parse: json
    view:
      kind: list
      item: {title: "#{{item.number}} {{item.title}}", link: "{{item.url}}"}
    frame: {x: 24, y: 520, w: 320}
    size: auto
  - id: today
    title: What changed today
    source:
      kind: prompt
      harness: claude
      prompt: >-
        In ~/acme-web, read today's commits and the open pull requests. Say in
        five short bullets what changed and what still waits for a decision.
      target: {workspace: acme}
    view: {kind: markdown}
    frame: {x: 360, y: 520, w: 320}
    size: auto
  - id: pad
    title: Actions
    source: {kind: none}
    view:
      kind: buttons
      columns: 3
      buttons:
        - {label: Tests, icon: play.fill, run: cd ~/acme-web && npm test, shell: true, target: {workspace: acme}, timeout: 10m}
        - {label: Lint, icon: checkmark, run: cd ~/acme-web && npm run lint, shell: true, target: {workspace: acme}}
        - {label: Staging, icon: arrow.up.circle, run: ~/acme-web/bin/deploy-staging, target: {workspace: acme}, timeout: 10m, hold: true}
    frame: {x: 696, y: 304, w: 320, h: 160}
    size: medium
  - id: open-staging
    title: Open staging
    source: {kind: none}
    view: {kind: launcher, icon: safari, url: "https://staging.example.com"}
    frame: {x: 696, y: 480, w: 320, h: 160}
    size: medium
```

- **The first two are app widgets.** They need nothing from the project.
- **`dev-server` is a copy of a session.** It shows the tmux session called
  `dev` in `acme`; a click opens it.
- **`today` asks Claude, and only when you press refresh.** A prompt runs
  when you ask, because every run costs tokens.
- **`commits` builds its own past.** A heatmap reads the days from the
  source, so it is full the moment you add it.

[Ask for a dashboard of your project](../guides/ask-for-a-project-dashboard.md)
has a prompt that makes a coding agent write a page like this one from the
project itself.

### Your coding agents

![A Home page for coding agents: the sessions waiting for you, every agent session, the scheduled tasks, the tokens, Claude Code's usage and the quick prompt](images/dashboard-agents.svg)

```yaml
format: 1
surface: home
widgets:
  - id: approvals
    type: devmachine-app/agent-approvals
    frame: {x: 24, y: 24, w: 480}
    size: auto
  - id: sessions
    type: devmachine-app/agent-sessions
    frame: {x: 520, y: 24, w: 480}
    size: auto
  - id: tasks
    type: devmachine-app/scheduled-tasks
    frame: {x: 24, y: 360, w: 320}
    size: auto
  - id: tokens
    type: devmachine-app/agent-usage-summary
    frame: {x: 360, y: 360, w: 320, h: 160}
    size: medium
  - id: claude
    type: claude-code/usage
    frame: {x: 696, y: 360, w: 304}
    size: auto
  - id: prompt
    type: devmachine-app/quick-prompt
    frame: {x: 24, y: 696, w: 976, h: 160}
```

Every widget here ships in a package, so nothing waits for approval. The
same page from the CLI:

```
devmachine widgets add devmachine-app/agent-approvals --page agents
devmachine widgets add devmachine-app/agent-sessions --page agents
devmachine widgets add devmachine-app/scheduled-tasks --page agents
devmachine widgets add devmachine-app/agent-usage-summary --page agents
devmachine widgets add claude-code/usage --page agents
devmachine widgets add devmachine-app/quick-prompt --page agents
```

## Engine

These views came with engine 1.9, as the control views did. A
`widget.yml` that uses one says `requires: {engine: ">= 1.9"}`, so an older
app shows "Needs a newer app" in its place. Written out in a board, where
there is no `requires`, an app or a CLI built before engine 1.9 refuses the
board, naming the view it does not know, and keeps the last layout it could
read.

The `painel.*` views came with engine 1.10. A `widget.yml` that uses one
says `requires: {engine: ">= 1.10"}`; the CLI refuses one that lets an app
on engine 1.9 try.
