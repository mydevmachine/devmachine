# Ship an app in a package

A package can carry apps, the way it carries widgets and themes. Add the
package to a machine or a workspace, and its apps appear in the sidebar of
everyone who uses it. A views screen in a package runs the package's own
commands, on the machine that has the package.

![The package acme-hub holds package.yml, bin/hub and apps/hub/app.yml. devmachine packages add acme-hub --machine main puts it on the machine main. Its app, Hub, shows in the sidebar of Devmachine for Mac, and the screen asks the CLI, which runs bin/hub items on main over SSH](images/app-in-a-package.svg)

A package can carry [widgets](../concepts/widgets.md) and apps side by
side: a widget for a tile on Home, and a board or views app for a page of
its own.

## Where the files go

Name a folder in `package.yml`:

```yaml
format: 1
name: acme-desk
scope: machine
summary: The Acme console and a status board, in the sidebar.
apps: apps
```

Each folder directly inside it that holds an `app.yml` is one app, called
`<package>/<folder>`:

```text
acme-desk/
  package.yml
  tasks/main.yml
  apps/
    console/app.yml
    status/app.yml
    status/board.yml
```

`name` in each `app.yml` is its folder's name. A link is refused: an app
has to stay inside its package.

Check it before you use it, from the folder that holds the package:

```text
$ devmachine packages validate acme-desk
acme-desk is fine
```

A mistake in an app is reported at its file and line, with what to do:

```text
acme-hub/apps/hub/app.yml: the screen runs "erase", which is not one of the package's commands: add it to `commands` in package.yml
```

## A web page

```yaml
format: 1
name: console
title: Console
summary: The Acme console, signed in once.
icon: terminal
order: 20
screen:
  kind: web
  url: https://console.example.com
```

A package writes no `profile`. The CLI makes one from the app's full
name, the same on every run, so each person who adds the package has a
login of their own.

A package's web page has no browser's bar unless it says `chrome: true`:
a package ships a screen, not a browser.

## A board with a starting layout

```yaml
format: 1
name: status
title: Status
icon: waveform.path.ecg
screen:
  kind: board
```

Its page is `<package>-<app>`, here `acme-desk-status`, so two packages
never land on the same page. A `board.yml` beside the `app.yml`, written
as a board with `surface: home`, is what the page starts as. The macOS
app copies it the first time the app opens and the page has no file yet.
After that the page is yours: a later version of the package does not
undo what you moved.

## A views screen that runs the package's commands

A views screen in a package runs commands of the package's `entrypoint`:

```yaml
format: 1
name: acme-hub
scope: machine
summary: The Acme hub, in the sidebar.
entrypoint: bin/hub
commands: [items, item, save, remove]
apps: apps
```

```yaml
screen:
  kind: views
  sources:
    items: {run: items, every: 60s}
  tabs:
    - id: items
      title: Items
      view: list
      source: items
      row: {title: "{name}"}
      actions:
        row:
          - {title: Remove, style: destructive, run: "remove {id}", confirm: true}
```

- `run: items` calls `bin/hub items` on the machine or workspace that has
  the package, the way `devmachine run --package acme-hub -- items` does.
- Every command a screen names must be in `commands`.
  `packages validate` says so when one is not.
- The entrypoint starts with `#!/usr/bin/env python3`, as for any
  package. See [the package format](../reference/package-format.md#kind-entrypoint-commands).
- When more than one machine has the package, the first is used.
  The app shows which one, and `devmachine apps data` and `apps run` take
  `--machine` to name another.

The screen reaches the machine through the CLI, over the same SSH it uses
for everything else. Nothing is opened on the machine for it: no port and
no web server.

This is the CLI's example package, `acme-hub`, as the macOS app draws it.
Its header names the machine the commands run on, `main`:

![A views screen called Hub, with the machine main named beside its title: tabs, a search field, two filters, rows grouped under headings with badges and buttons, and a detail panel for the row Tracker](images/views-app.png)

## When a package's app shows

`devmachine apps list` lists every app of every package it can reach: the
pinned release and your own packages. An app of a package that is on no
machine or workspace is listed as unavailable, with the command that adds
the package, and the macOS app leaves it out:

```text
acme-desk/console  (local)  Console
  web https://console.example.com  sidebar  order 20  unavailable: add the package: devmachine packages add acme-desk --machine <name>
```

Each app carries its package's trust, as a widget does: `official` for
the pinned release, `local` for a package you wrote, `third-party` for one
fetched from a git address. Before a views screen of yours or of a
third-party package runs anything, the macOS app asks you.

A CLI from before apps ignores `apps:`. That only keeps the apps out of
its list, so a package with apps needs no `requires.cli`.

A package's app is the package's file: `apps edit` and `apps remove`
leave it alone. To hide one, take the package off the machine.
