# Widgets

The app's Home is a canvas of widgets: a clock, a summary of your sessions,
your machines, the usage of each coding agent. You move them, resize
them, minimize them, and add or remove them. Where each one sits is kept in
a plain file, so the app, the CLI and your coding agent can all change it.

## What a widget is

A widget is a small file, `widget.yml`, that says two things: where the
data comes from, and how the app draws it. It holds no code. The app does
the work; the file only picks from what the app offers.

```
devmachine widgets list
```

lists every widget you can use. `devmachine widgets help claude-code/usage`
says what one widget takes.

[The widgets you can add](#the-widgets-you-can-add) draws each one, and
[the views you can write](#the-views-you-can-write) draws what a widget of
your own can look like.

## Widgets and apps

A widget is one tile among others. When you want a whole page of them
about one thing, such as a server, a project or a customer, make it a
[board app](../apps/board-apps.md): a page of Home with a place of its own
in the sidebar, one press away.

```
devmachine apps add ops --board --icon chart.bar
devmachine widgets add devmachine-app/machines --board home --page ops
```

When you need to act on the data, not only look at it, write a [views
app](../apps/views-apps.md) instead: a list to search, a panel for one
item, forms and buttons that run your commands. See [Apps](../apps/index.md).

![Three columns. A widget: a tile you glance at, on Home, the sidebar, the Context tab or the menu bar. A board app: a page of widgets with its own place in the sidebar. A views app: a list, a detail panel and buttons, from a YAML file and a command](../apps/images/widget-board-or-views.svg)

## Widgets come in packages

Every widget ships inside a [package](packages.md), next to the role
that installs the tool behind it. `claude-code/usage` is the `usage`
widget of the `claude-code` package. The app's own widgets, such as the
clock, are in the `devmachine-app` package.

A widget that only shows what the app already knows — the clock, your
machines, coding agent usage — works without adding its package anywhere. A
widget that reads something a package installs needs that package added
to a machine and synced first; `widgets list` says so, and names the
command. See [why widgets come from packages](../how-it-works/widgets-come-from-packages.md).

From engine 1.1 a widget can also show the output of a command, a web
address, an answer from a coding agent, or a live copy of a session —
on your computer, a machine or a workspace. A command, prompt or session
widget runs what its package installs, so it needs the package added and
synced; a web address needs nothing. See [the widget
format](../reference/widget-format.md#sources).

Your own packages can ship widgets too. Write a `widgets:` folder in the
package (see [the widget format](../reference/widget-format.md)), then
check it:

```
devmachine widgets validate ~/.config/devmachine/packages/my-package
```

A widget in your own package replaces the release's package of the same
name, the same way your packages always do.

A package can also feed its widgets with one of its own commands — a
package provider, such as `devmachine-app/stats` — run on a machine
through the CLI. And anybody can publish a package with widgets:
`devmachine packages install <git-address>` brings it in, and its widgets
that run code ask before they run. See [where a public widget comes
from](../how-it-works/where-a-public-widget-comes-from.md).

## Areas and boards

An area is a place in the app that holds widgets. There are five:

- **Home**, a free canvas: each widget has a place and a size. A widget that
  has a natural height (a summary, a list, some text) can follow its content
  with `size: auto`.
- **The sidebar**, on the left: a list, top to bottom. The workspace list
  is one widget there, so you can put others above or below it.
- **The Context tab**, the first tab of the Context panel (the right-hand
  panel next to a session, with the tabs Context, Preview, Files, Git and
  Chat): a list too. Each of its sections (shortcuts, publish a port, monitors, shells,
  sub-agents, to-do, pull requests, links, ask) is one widget. Ask answers a
  question about the session without typing into it; see
  [chats](../how-it-works/chats.md#asking-about-a-session).
- **The menu bar title**, at the top of the screen: up to three short
  widgets in a row, "❯_" and the number of open pull requests unless you
  change it.
- **The menu bar popover**, what opens when you click it: each widget is
  a tab, Pull Requests and Usage unless you change it.

The sidebar's top bar and footer, and the Context panel's other tabs
(Preview, Files, Git, Chat), stay as they are: they are not widgets. Neither
is the popover's footer (Open, Stats, Published apps, the color picker, Quit).

Each area has a board in `<config>/boards/`: `home.yml`, `sidebar.yml`,
`context-sidebar.yml`, `menubar.yml` and `menubar-panel.yml`. Home can have
more pages, each a file in `boards/home/` (see
[Home has pages](../how-it-works/home-has-pages.md)), and a page can have
a place of its own in the sidebar as a [board app](../apps/board-apps.md).
Home's board
says where each widget is and how big:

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
  - id: machines
    type: devmachine-app/machines
    frame: {x: 352, y: 24, w: 320}
    size: auto
    minimized: false
    z: 2
```

`size: auto` has no `h`: the app draws the widget as tall as what it shows,
so it is never taller than its content. If you resize it shorter, the
height you chose stays, up to the content. See [why a widget is as tall as
what it shows](../how-it-works/why-a-widget-is-as-tall-as-what-it-shows.md).

A sidebar's board is just the list, in order:

```yaml
format: 1
surface: sidebar
widgets:
  - id: workspaces
    type: devmachine-app/workspaces
    size: auto
```

When a sidebar or menu bar board is missing, the app writes the board
that draws that area as it always looked, and the CLI reads a missing one
the same way. Settings → Appearance can reset each one.

The Context tab hands its widgets the selected session's context:
`machine`, `session`, `workspace`, `path` (the session's folder), `repo`
and `branch` (from Git), and `harness` (the coding agent). Switching sessions runs each
widget again with the new values. A widget written in place that uses
them, such as a command reading `{{context.path}}`, asks you to allow it
again for each new set of values.

The menu bar title runs its widgets whenever the app runs, at most every
30 seconds; the popover runs its own only while it is open. See [what
runs in the menu bar](../how-it-works/what-runs-in-the-menu-bar.md).

Edit a board by hand, from the app, or with the CLI:

```
devmachine widgets add claude-code/usage --set harness=codex
devmachine widgets add claude-code/usage --board context-sidebar --after todo
devmachine widgets move usage --before shortcuts --board context-sidebar
devmachine widgets move usage-panel --before pull-requests-panel --board menubar-panel
devmachine widgets remove usage
```

The app sees a change to the file within a second. A board with a mistake
is never written over: the app keeps the last good layout and says which
line is wrong, and the CLI refuses to change it until it is fixed.

A board can also hold a widget written in place, with a title, a source
and a view and no package — a quick `df` on a workspace, say. One that
runs something waits until you press Allow. See [the widget
format](../reference/widget-format.md#a-widget-written-in-the-board).

### Changing one copy

The same widget can sit on a board twice and look different: each entry
may give it its own `title`, its own `every` (how often it runs) and its
own input values in `with`. In the app, ⋯ → **Edit…** changes them, and
⋯ → **Choose …** picks from a widget's lists, such as which machines it
shows. A widget written in the board is edited the same way, and changing
what it runs asks for your approval again.

## The widgets you can add

The release ships 27 widgets, in three packages: `devmachine-app`,
`claude-code` and `codex`. `devmachine widgets list` prints them for your own
setup, with any your own packages add. All of them show what the app already
knows, so they work with nothing installed. The one exception is
`devmachine-app/machine-stats`: it reads the machine, so that machine needs
the `devmachine-app` package added and synced.

### On Home

![Nine Home widgets drawn as cards: the clock, the summary, a disk gauge, the machines, the tokens and three usage cards](images/widgets-home.svg)

| Widget | What it shows | Where it fits |
| --- | --- | --- |
| `devmachine-app/clock` | The time, the date and the computer the app runs on. | Home, sidebar, Context tab |
| `devmachine-app/summary` | How many sessions, coding agent sessions and workspaces are open. | Home, sidebar, Context tab |
| `devmachine-app/machines` | Each machine, online or not, with its CPU, memory, disk and readiness. Input `machines`: which ones; none picked shows them all. | Home, sidebar, Context tab |
| `devmachine-app/machine-stats` | How full one machine's disk is, read on the machine every minute. Input `machine`: the machine to read. | Home, sidebar, Context tab |
| `devmachine-app/usage` | One coding agent's usage windows, how much of each is used and when it resets. Input `harness`: `claude` or `codex`. | Home, sidebar, Context tab |
| `claude-code/usage` | Claude Code's usage windows. | Home, sidebar, Context tab |
| `codex/usage` | Codex's usage windows. | Home, sidebar, Context tab |
| `devmachine-app/agent-usage-summary` | Tokens across your coding agents: today, the last seven days, per agent and per model. | Home |

```
devmachine widgets add devmachine-app/clock
devmachine widgets add devmachine-app/machines --set machines=main,backup
devmachine widgets add devmachine-app/machine-stats --set machine=main
devmachine widgets add devmachine-app/usage --set harness=codex
devmachine widgets add claude-code/usage --board sidebar --after workspaces
```

### Agents on Home

![Five agent widgets drawn as cards: approvals, sessions, pull request checks, scheduled tasks and the quick prompt](images/widgets-agents.svg)

| Widget | What it shows | Where it fits |
| --- | --- | --- |
| `devmachine-app/agent-approvals` | The coding agent sessions waiting for you, oldest first, with their options to answer. | Home |
| `devmachine-app/agent-sessions` | Every coding agent session and what it is doing: working, waiting for you, done or idle. | Home |
| `devmachine-app/pull-request-checks` | Each open pull request with the state of its checks, the failing ones first. | Home |
| `devmachine-app/scheduled-tasks` | Each scheduled task: when it runs next and how its last run ended. | Home |
| `devmachine-app/quick-prompt` | A field that sends one prompt to a coding agent in a new chat, and where the answer went. | Home |

```
devmachine widgets add devmachine-app/agent-approvals --page agents
devmachine widgets add devmachine-app/agent-sessions --page agents
devmachine widgets add devmachine-app/quick-prompt --page agents
```

`--page agents` puts them on a Home page of their own, and makes the page
when it is not there. [Agent widgets](../how-it-works/agent-widgets.md) says
why an answer takes two taps and why the tokens widget shows no cost.

### In the Context tab

![The Context tab drawn as a column, with the widget behind each of its nine sections named](images/widgets-context.svg)

Each section of the Context tab is one widget, and each reads the selected
session. They fit the Context tab only.

| Widget | What it shows |
| --- | --- |
| `devmachine-app/shortcuts` | Skill buttons for the machine or workspace of the selected session. |
| `devmachine-app/publish-port` | A button that publishes a port of the selected workspace on a subdomain, when a machine runs Caddy. |
| `devmachine-app/monitors` | The monitors running in the selected session. |
| `devmachine-app/shells` | The background shells of the selected session. |
| `devmachine-app/sub-agents` | The sub-agents the selected session started, and whether each still runs. |
| `devmachine-app/todo` | The plan of the selected session and its to-do list. |
| `devmachine-app/pull-requests` | The pull requests of the selected session, with their checks and review state. |
| `devmachine-app/links` | The links the selected session mentioned. |
| `devmachine-app/ask` | A field that asks a question about the selected session without interrupting it. |

```
devmachine widgets move todo --before shortcuts --board context-sidebar
devmachine widgets remove links --board context-sidebar
devmachine widgets add devmachine-app/machine-stats --board context-sidebar --set machine=main
```

### In the sidebar and the menu bar

![The sidebar's workspace list, the two widgets of the menu bar title, and the two tabs of the menu bar popover](images/widgets-sidebar-menubar.svg)

| Widget | What it shows | Where it fits |
| --- | --- | --- |
| `devmachine-app/workspaces` | Your machines and workspaces with their sessions, in the order you drag them. A board holds it once. | Sidebar, Context tab |
| `devmachine-app/brand` | The Devmachine mark, the first thing in the menu bar. | Menu bar title |
| `devmachine-app/open-pull-requests` | How many of your pull requests are open, hidden when there are none. | Menu bar title |
| `devmachine-app/pull-requests-panel` | Your open pull requests by owner, with their checks and review state. | Menu bar popover, Home, sidebar, Context tab |
| `devmachine-app/usage-panel` | Every coding agent's usage windows side by side. | Menu bar popover |

```
devmachine widgets add devmachine-app/pull-requests-panel
devmachine widgets move usage-panel --before pull-requests-panel --board menubar-panel
devmachine widgets remove open-pull-requests --board menubar
```

## The views you can write

When no widget fits, write one in a board: a `source`, which says where the
data comes from, and a `view`, which says how the app draws it. A source is
a command, a web address, a prompt for a coding agent, a session, or a
package's own command. These are the views. [The widget
format](../reference/widget-format.md#views) lists every field of each.

### A value, some text or a page

![Nine views drawn as cards: text, number, status, gauge, sparkline, list, markdown, web and terminal](images/views-values.svg)

| View | What it draws |
| --- | --- |
| `text` | What a command printed. |
| `number` | One number, with a unit. |
| `status` | A state: fine, warning or down. |
| `gauge` | A value between a minimum and a maximum, with a warning and a critical mark. |
| `sparkline` | The last values as a line. |
| `list` | Rows with a title, a subtitle, a state and a link. |
| `markdown` | A coding agent's answer, or any text. |
| `web` | A web page. |
| `terminal` | A live, read-only copy of a session's screen. |

The nine cards above, as they are written in a board. On Home each one also
takes a `frame`:

```yaml
  - id: disk
    title: Disk on main
    source: {kind: command, run: df, args: [-h], target: {machine: main}, every: 60s}
    view: {kind: text}

  - id: issues
    title: Open issues
    source:
      kind: command
      run: cd ~/acme-web && gh issue list --json number --jq length
      shell: true
      target: {workspace: acme}
      every: 5m
      parse: number
    view: {kind: number, unit: issues}

  - id: api
    title: API
    source: {kind: url, url: "https://example.com/health", every: 30s}
    view: {kind: status, ok: "< 300", warn: "< 500"}

  - id: disk-gauge
    title: Disk on backup
    source: {kind: provider, name: devmachine-app/stats, target: {machine: backup}, every: 60s}
    view: {kind: gauge, value: "{{json.disk.used_percent}}", unit: "%", warn: 80, crit: 90}

  - id: load
    title: Load on main
    source: {kind: provider, name: devmachine-app/stats, target: {machine: main}, every: 30s}
    view: {kind: sparkline, value: "{{json.load.load1}}"}

  - id: deploys
    title: Last deploys
    source:
      kind: command
      run: cd ~/acme-web && gh run list --workflow deploy.yml --limit 5 --json displayTitle,conclusion,url
      shell: true
      target: {workspace: acme}
      every: 5m
      parse: json
    view:
      kind: list
      item: {title: "{{item.displayTitle}}", subtitle: "{{item.conclusion}}", link: "{{item.url}}"}

  - id: today
    title: Today in acme-web
    source:
      kind: prompt
      harness: claude
      prompt: In ~/acme-web, say in three bullets what changed today.
      target: {workspace: acme}
    view: {kind: markdown}

  - id: status-page
    title: Status page
    source: {kind: url, url: "https://status.example.com", every: 5m}
    view: {kind: web, zoom: 0.8}

  - id: dev
    title: acme · dev
    source: {kind: session, target: {workspace: acme}, session: dev, every: 2s}
    view: {kind: terminal, tail: 40}
```

A widget that runs a command, a prompt or a session waits until you press
**Allow** on it in the app. The web address ones do not ask. See [why a widget an agent wrote waits for
you](../how-it-works/why-an-agent-written-widget-waits.md).

### A dashboard

![Eight dashboard views drawn as cards: stat, progress, top, timeseries, grid, uptime, heatmap and log](images/views-dashboard.svg)

| View | What it draws |
| --- | --- |
| `stat` | One number, how it moved over a window, and its history. |
| `progress` | A value against a goal, as a ring. |
| `top` | The items of a list, sorted, each with a bar. |
| `timeseries` | One value over 1 hour, 24 hours or 7 days. |
| `grid` | One coloured cell per item of a list. |
| `uptime` | A state checked on every run, as a strip of slices with a percent. |
| `heatmap` | Activity by day. |
| `log` | The last lines that match a pattern, with the matches marked. |

[Dashboard widgets](../how-it-works/dashboard-widgets.md) has an example of
each, the reason behind each one, and
[three whole pages to start from](../how-it-works/dashboard-widgets.md#whole-pages-to-start-from).

### A control

![Seven controls drawn as tiles: a button, a button to hold, a toggle, a slider, a select, a launcher and a grid of buttons](images/views-controls.svg)

| View | What it does |
| --- | --- |
| `button` | A press runs one command. With `hold: true` it runs only after a one second hold. |
| `toggle` | Reads a state and switches it: one command reads, one turns on, one turns off. |
| `slider` | Reads a number and sets it. |
| `select` | Reads which option is the current one; choosing another runs that option's command. |
| `launcher` | Opens a web page, a session or a workspace. It runs nothing and never asks. |
| `buttons` | 1 to 12 buttons in one widget. |

[Control widgets](../how-it-works/control-widgets.md) has an example of
each, and says what one approval covers.

## Ask for one instead

You do not have to write any of this. With [devmachine's
skills](agent-skills.md) added, a coding agent reads the same list and
writes the board for you:

```
Put my open pull requests and Codex usage on a new Home page called work.
```

See [ask for a dashboard of your project](../guides/ask-for-a-project-dashboard.md)
and [ask for a dashboard of a server](../guides/ask-for-a-server-dashboard.md).
To open the page from the sidebar, make it a [board
app](../apps/board-apps.md).
