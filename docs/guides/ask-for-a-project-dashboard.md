---
description: "One prompt makes your coding agent read a project and write a Home page for it in the Mac app: pull requests, agent sessions, uptime, logs and buttons for the commands you run by hand."
category: Mac app
minutes: 10
level: Beginner
needs:
  - "Devmachine for Mac"
  - "A workspace with the project in it, acme and ~/acme-web here"
  - "devmachine's skills on your computer"
related:
  - ask-for-a-server-dashboard.md
  - scheduled-tasks.md
---
# Ask for a dashboard of your project

A Home page in the Mac app is a plain file. Your coding agent can write one,
so you can ask for a dashboard instead of building it. This guide gives you
the prompt, says what the agent does with it, and shows how to change the
page afterwards.

![A Home page for one project: pull request checks, agent sessions, an uptime bar, commits by day, the dev server's screen, test coverage, open issues, what changed today, a grid of buttons and a launcher](../how-it-works/images/dashboard-project.svg)

**You need:**

- Devmachine for Mac.
- A workspace with the project in it. Below it is `acme`, and the project
  is in `~/acme-web`. Write your own names in their place.
- devmachine's skills on your computer, so the agent knows the widgets:

  ```
  devmachine skills add
  ```

## 1. Ask

Open the Operator in the app, or a Claude Code or Codex session on your own
computer. Send this, with your names:

```
Make a Home page called acme-web for the project in ~/acme-web
on the workspace acme.

First read the project and change nothing: the README, the
scripts in package.json or the Makefile, the compose file, the
CI workflows, and any address where the app says it is
healthy. Tell me what you found in five lines, and ask me what
you could not find.

Then write the page with what fits this project:
- its pull request checks and its agent sessions;
- an uptime bar for each address that answers, staging and
  production;
- its services as a status grid, if it runs in Docker;
- the last errors and warnings of its log;
- one button for each command I run by hand: the tests, the
  linter, a deploy. Make me hold any button that deploys,
  restarts or deletes.

Use a widget from `devmachine widgets list` when one fits.
Validate the board. Then tell me which widgets wait for my
Allow, and what each one runs.
```

## 2. What the agent does

1. **It reads the project.** The project is on the workspace, so the agent
   reads it through `devmachine run`. It asks you before each command that
   reaches the machine.
2. **It tells you what it found.** The scripts, the services, the
   addresses. Correct it here: a wrong health address is cheaper to fix now
   than on the page.
3. **It picks widgets.** `devmachine widgets list` gives it the ones that
   ship in a package, such as `devmachine-app/pull-request-checks`. What no
   package has, it writes in the board as a `source` and a `view`.
4. **It writes `boards/home/acme-web.yml`** in your configuration folder,
   and checks it with `devmachine widgets validate`.

The app sees the new file within a second. The dots under Home show one
more page.

## 3. Allow what runs

A widget the agent wrote that runs a command shows **Allow** and **Deny**
instead of running. The card says what will run, where and how often. Read
it, then press Allow.

- A grid of buttons is approved as a whole: one Allow covers every button.
- The agent cannot approve its own widgets. That is on purpose: see [why a
  widget an agent wrote waits for
  you](../how-it-works/why-an-agent-written-widget-waits.md).
- If a command changes later, the widget asks again.

## 4. Change it by asking

The page is a file, so the next request edits it:

```
On the acme-web page, make the staging bar check every 30
seconds.
```

```
Add a stat card with how long the last test run took, and put
it under the uptime bar.
```

```
Take the commits heatmap off. Put the dev server's session
there instead.
```

You can also move and resize the widgets by hand in the app. The agent
reads the file before each change, so it keeps what you moved.

## Prompts for other kinds of project

Change the list in the middle of the prompt. The first and the last
paragraphs stay.

**A site with no backend:**

```
- an uptime bar for the public address;
- the last deploys from the CI, as a list with a link each;
- a button that builds it and one that deploys it, the deploy
  on hold.
```

**An API:**

```
- an uptime bar for /health, and a stat card with how long it
  takes to answer;
- the error lines of its log, matching
  "error|timeout|5[0-9][0-9]";
- the database's size as a progress ring against the disk;
- a toggle for maintenance mode.
```

**A project a coding agent works on all day:**

```
- the agent approvals and agent sessions widgets at the top;
- the pull request checks;
- a prompt widget that says in five bullets what changed
  today, run only when I press refresh;
- the session called dev, as a terminal.
```

## When something is off

- **The agent says it does not know a view.** The CLI is older than the
  widget. Run `devmachine update`.
- **A widget shows an error instead of a value.** Its command failed on the
  workspace. The card shows why; ask the agent to fix that one widget.
- **A stat card says "Collecting history…".** The app keeps the past only
  while the page is on screen. See [dashboard
  widgets](../how-it-works/dashboard-widgets.md#where-the-past-comes-from).

## Next

- Give the page a place of its own in the sidebar, as a [board
  app](../apps/board-apps.md): `devmachine apps add project --board --page
  <page>`.
- [The whole board of the page above](../how-it-works/dashboard-widgets.md#one-project),
  to read or to copy.
- [Every widget and every view, drawn](../concepts/widgets.md#the-widgets-you-can-add).
- [The widget format](../reference/widget-format.md), every field.
