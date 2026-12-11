# The app format

An app is a named place in the macOS app: it may sit in the sidebar, the
column of icons at the window's left edge, after Home, Sessions and the
other built-in places, and it opens one screen that
fills the page. The screen is a web page that stays logged in, or a board
of widgets. Nothing in an app runs: it is one small file.

There are two ways to have one. You add your own with `devmachine apps
add`, and a package can carry some, the same way a package carries widgets
and themes.

```text
devmachine apps add chat --title Chat --url https://chat.example.com --icon bubble.left.and.bubble.right
devmachine apps add monitoring --board --icon chart.bar
devmachine apps list
```

## Where an app lives

Your own apps are in your configuration, one file each:

```text
<config>/apps/<name>.yml
```

`devmachine apps add`, `edit` and `remove` write there, and commit the
change when the configuration is a git repository. Writing the file by
hand works too.

A package names a folder in its `package.yml`:

```yaml
apps: apps
```

Each folder directly inside it that holds an `app.yml` is one app, called
`<package>/<folder>`. A folder without an `app.yml` is ignored, and a link
is refused: an app has to stay inside its package.

```text
acme-desk/
  package.yml
  tasks/main.yml
  apps/
    console/app.yml
    status/app.yml
    status/board.yml
```

## A whole app

A web page:

```yaml
format: 1
name: chat
title: Chat
summary: The team chat, signed in once.
icon: bubble.left.and.bubble.right
sidebar: true
order: 10
screen:
  kind: web
  url: https://chat.example.com
  profile: 0b9d6a1e-6f0c-4c58-9d5e-2f1a7c3b4d5e
```

A board:

```yaml
format: 1
name: monitoring
title: Monitoring
icon: chart.bar
screen:
  kind: board
  page: monitoring
```

## The keys

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `format` | number | yes | — | the shape of this file; this CLI reads format 1 |
| `name` | string | yes | — | the app's name, which is its file or folder name |
| `title` | string | yes | — | what the sidebar and the command palette call it |
| `summary` | string | no | — | one line saying what it is for |
| `icon` | string | no | — | an SF Symbol name; left out, the app finds its own |
| `sidebar` | boolean | no | true | whether it sits in the sidebar; off, it opens from the command palette |
| `order` | number | no | 0 | its place among the apps in the sidebar, lowest first; a tie goes by title |
| `screen` | mapping | yes | — | the one screen it opens |

A name is lower case letters, digits and dashes, starts with a letter and
is at most 32 long. A title is at most 40 characters; the sidebar has room
for about eight before it shrinks the text. `order` goes from 0 to 9999.
The apps always come after the built-in places, whatever their order.

**An app with no `icon` finds its own.** A web app is drawn with the
favicon of its site: the macOS app fetches it once, keeps it on disk and
looks again after a week. Until it arrives, and for a site that has none
or for a board, the app is a tile with the initials of its title. Nothing
in the sidebar waits for the network.

Write `icon` to choose instead. It is the name of an
[SF Symbol](https://developer.apple.com/sf-symbols/), such as `globe` or
`chart.bar`, and it wins over the favicon. The CLI checks only how the
name is written; a name macOS does not have is drawn as the tile.
`devmachine apps edit <name> --icon ""` takes the choice back out.

`sidebar` was first called `rail`. A file written with `rail`, and the
`--rail` flag, still work; `devmachine apps edit` writes the file back with
`sidebar`. Writing both is a problem.

An unknown key is a problem, not something skipped. A typo in `sidebar`
would otherwise leave an app in the sidebar that somebody meant to hide.

## The screens

`screen.kind` chooses what the app opens, and decides which other keys
`screen` takes.

### `web`

| Key | Type | Required | What it is |
| --- | --- | --- | --- |
| `url` | string | yes | the `https://` or `http://` address it opens on |
| `profile` | string | no | the UUID its cookies and storage are kept under |

The page fills the app's centre, with back, forward and reload above it.
A link followed inside the page stays in the app.

**Every web app has a profile of its own.** Its cookies, local storage and
cache are kept under that UUID, on disk, apart from every other app and
from the web widgets and previews, which keep nothing. That is what keeps
you logged in across restarts of the app, and what lets two apps be signed
in to the same site as two different people.

`devmachine apps add` makes the UUID and writes it. Changing the `url`
keeps it, so moving an app to another address does not log it out. A
package's app writes no `profile`: the CLI derives one from the app's full
name, the same on every run, so each person who installs the package gets
a login of their own without the package inventing an identity.

Removing an app removes its profile: the macOS app deletes the cookies
and storage of a profile that no listed app uses any more.

An address with a user or a password in it is refused. The file is in a
git repository, and that is not where a password goes: sign in on the
page.

### `board`

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `page` | string | no | the app's name | the page of Home it opens |

**A board app is a page of Home with a place of its own.** Its widgets
are in `<config>/boards/home/<page>.yml`, a board like any other
([the widget format](widget-format.md)), so everything that edits a page
of Home edits it:

```text
devmachine widgets add devmachine-app/clock --board home --page monitoring
```

The page also stays among Home's own pages. An app does not hide it
there: it is the same board, reached two ways.

For a package's app the default page is `<package>-<app>`, so two
packages never land on the same one. A package can ship what the page
starts as, in a `board.yml` beside its `app.yml`, written as a board with
`surface: home`. The macOS app copies it to the page the first time the
app is opened and the page has no file yet. After that the page is yours:
a later version of the package does not overwrite what you moved.

`packages validate` checks the shape of that `board.yml`. It does not
check that the widgets it names exist: a package is validated alone,
without the catalog its board draws from. A widget the app cannot resolve
says so in its own frame.

## When a package's app shows

`apps list` lists every app of every package it can reach, in the pinned
release and in your own packages. An app of a package that is not on any
machine or workspace is listed as unavailable, with the command that adds
the package, and the macOS app leaves it off the sidebar. Add the package and
it appears.

Your own apps are always available.

Each app carries the trust of its package, as a widget does: `official`
for the pinned release, `local` for a package you wrote, `third-party`
for one fetched from a git address. Your own apps are `local`.

A CLI from before apps ignores `apps:`. That only keeps the apps out of
its list, so a package with apps needs no `requires.cli`.

## The rules and what each one says

| What is wrong | What it says |
| --- | --- |
| no `format`, or one this CLI does not read | `format is missing: write format: 1`, `format 2 is not one this CLI reads: it reads format 1` |
| `name` is not the file or folder name | `name "talk" does not match where the app lives: it is "chat" there` |
| `name` is not written as a name | `name "My_App": use lower case letters, digits and dashes, starting with a letter, at most 32` |
| no `title`, an empty one, or one too long | `title is missing: it is what the sidebar calls the app`, `title is 52 characters long: at most 40` |
| `icon` is not written as an SF Symbol name | `icon "Not A Symbol" is not an SF Symbol name, such as globe or bubble.left.and.bubble.right` |
| `sidebar` is not a boolean | `sidebar is true or false` |
| `sidebar` and its old name `rail` together | `sidebar is written twice: rail is its old name, so keep only sidebar` |
| `order` out of range | `order is a whole number from 0 to 9999` |
| a key the format does not have | `unknown key "color": an app takes format, name, title, summary, icon, sidebar, order, screen` |
| no `screen`, or no `kind` | `screen is missing: write screen: {kind: web, url: https://example.com}`, `screen.kind is missing: web or board` |
| a `kind` this CLI does not know | `screen.kind "native" is not one this CLI knows: web or board` |
| a key of another kind | `unknown key "page": a web screen takes kind, url, profile` |
| `url` missing or not a web address | `screen.url is missing: the address a web screen opens on`, `screen.url "chat.example.com" must start with https:// or http://` |
| `url` with a user or password | `screen.url "…" must not carry a user or a password` |
| `profile` is not a UUID | ``screen.profile "mine" is not a lower case UUID: `devmachine apps add` writes one`` |
| `profile` in a package | `screen.profile is not written in a package: each person's is made from the app's name` |
| `page` is not a page name | `screen.page "home": use lower case letters, digits and dashes, at most 32, and not "home"` |
| a package's default page is too long | `its page would be "…", which is longer than 32: write a shorter screen.page` |
| a board app of yours named `home` with no `page` | ``home would open the page "home" of Home, which is not a page of its own: give it another with screen.page, or `devmachine apps edit home --page <page>` `` |
| a package's `app.yml` is a link | `app.yml must be a real file, not a link or a folder: it has to stay inside its package` |
| a `board.yml` beside a web app | `only a board app ships a board.yml: this screen is web` |
| a shipped board for another surface | `surface "sidebar": a board app is a page of Home, so its board says surface: home` |

## What the commands print

`devmachine apps list --format json` is what the macOS app reads:

```json
{
  "format": 1,
  "packages_release": "v0.20.0",
  "apps": [
    {
      "id": "chat",
      "package": "",
      "app": "chat",
      "title": "Chat",
      "summary": "",
      "icon": "bubble.left.and.bubble.right",
      "sidebar": true,
      "rail": true,
      "order": 10,
      "origin": "config",
      "trust": "local",
      "version": "",
      "path": "/Users/alice/.config/devmachine/apps/chat.yml",
      "screen": {
        "kind": "web",
        "url": "https://chat.example.com",
        "profile": "0b9d6a1e-6f0c-4c58-9d5e-2f1a7c3b4d5e"
      },
      "available": true,
      "unavailable_reason": ""
    }
  ],
  "problems": []
}
```

`id` is the app's name for one of your own and `<package>/<app>` for a
package's. `icon` is `""` for an app that wrote none. `rail` repeats
`sidebar` for a macOS app built before the key was renamed. `origin` is `config`, `release` or `local`. The apps are in
sidebar order. Nothing is left for the reader to work out: a web screen
always has its `profile`, and a board screen has its `page`, the `board`
file behind it and, when the package ships one, the `default_board` the
page starts as.

A problem is `{"path", "line", "message"}`, with `line` left out when the
problem is about the whole file. When the packages cannot be read at all,
because nothing is pinned and the network is down or `packages.lock`
does not read, your own apps are still listed and the reason is one more
problem.

`apps add`, `edit` and `remove` print `{"app", "path"}` or
`{"path", "removed"}`. `apps schema --json` prints the keys and the
screen kinds as data, which is what an agent writing an app reads first.
