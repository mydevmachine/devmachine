---
description: "One prompt makes your coding agent look at a machine and write a Home page for it in the Mac app: load, memory, disk, services, the site's uptime, the last errors and a few buttons."
category: Mac app
minutes: 10
level: Beginner
needs:
  - "Devmachine for Mac"
  - "A machine with the devmachine-app package, main here"
  - "devmachine's skills on your computer"
related:
  - ask-for-a-project-dashboard.md
  - docker-site-on-8080.md
---
# Ask for a dashboard of a server

`devmachine stats` tells you how a machine is doing when you ask. A Home
page in the Mac app shows it all the time, with its past. This guide gives
you a prompt that makes your coding agent write that page.

![A Home page with stat cards for load and memory, a disk ring, a load chart, a grid of services, an uptime bar, a log, a top list of containers, a toggle, a grid of buttons and a launcher](../how-it-works/images/dashboard-server.svg)

**You need:**

- Devmachine for Mac.
- A machine with the `devmachine-app` package. Below it is `main`. A new
  machine has the package already; check with `devmachine packages list`.
- devmachine's skills on your computer: `devmachine skills add`.

## 1. Ask

Open the Operator in the app, or a Claude Code or Codex session on your own
computer. Send this, with your names:

```
Make a Home page called main for the machine main.

First look and change nothing: what `devmachine stats` says,
which containers run, and which sites `devmachine expose list`
shows. Tell me what you found in five lines.

Then write the page:
- stat cards for the load and the memory, and a ring for the
  disk, all read from devmachine-app/stats;
- the load over time;
- the containers by CPU, as a top list;
- an uptime bar for each published site;
- the last errors and warnings of the web server's log;
- a button that restarts each service I name, on hold.

Validate the board. Then tell me which widgets wait for my
Allow, and what each one runs.
```

The agent asks before each command that reaches the machine. Looking is
enough here: nothing in the prompt changes the server.

## 2. Allow what runs

The app shows **Allow** and **Deny** on each widget the agent wrote that
runs a command. The card says what will run and where. Press Allow on the
ones you agree with.

A button that restarts a service is real power. Keep `hold: true` on it, so
it runs only after a one second hold.

## 3. Leave it on screen

A stat card, a time series and an uptime bar draw a past. The app keeps
that past only while the page is on screen, so a page you never look at has
nothing to show. Two ways to keep it running:

- Put Home in its own window on a second display: **Open Home in Its Own
  Window** in the View menu.
- Keep the past where the number comes from, and let the widget read it.
  [Dashboard widgets](../how-it-works/dashboard-widgets.md#where-the-past-comes-from)
  says why.

## More than one machine

Ask for one page per machine, or for one page that compares them:

```
Make a Home page called fleet: the machines widget at the top,
then one row per machine with its load as a stat card and its
disk as a ring.
```

## Next

- Give the page a place of its own in the sidebar, as a [board
  app](../apps/board-apps.md): `devmachine apps add server --board --page
  <page>`.
- [The whole board of the page above](../how-it-works/dashboard-widgets.md#a-server-at-a-glance),
  to read or to copy.
- [Ask for a dashboard of your project](ask-for-a-project-dashboard.md).
- [Every widget and every view, drawn](../concepts/widgets.md#the-widgets-you-can-add).
