# Apps

An app is a place of your own in the macOS app's sidebar. It sits after
Home, Sessions and the other built-in places, and it opens one screen that
fills the window. That screen is one of three things:

- **A web page that stays logged in.** A tool you use in a browser tab
  today, such as a chat, a dashboard or an admin page, moves into the app.
  It keeps its own cookies, so you sign in once, and two apps can be signed
  in to the same site as two different people.
- **A board.** A page of Home with a place of its own: widgets for a
  project, a server or a customer, one press away.
- **A views screen.** A screen the app draws itself from one YAML file:
  tabs, lists, detail panels, forms and buttons. Its data comes from a
  command that prints JSON, and every button runs a command. There is no
  web page, no server and no front end to write.

```text
devmachine apps add chat --title Chat --url https://chat.example.com
devmachine apps add ops --board --icon chart.bar
devmachine apps list
```

![A sidebar with Home, Sessions and the other built-in places, then three apps: Chat opens a web page, Status opens a board of widgets, and Notes opens a views screen with a list, a detail panel and buttons](images/what-an-app-is.svg)

Here is Home in the macOS app with three apps in the sidebar, under the
built-in places: Chat, Status and Team Notes. The plus under them shows
when the pointer is over it, and adds another.

![Home in the macOS app, with the apps Chat, Status and Team Notes in the sidebar under the built-in places, and a plus to add one](images/apps-in-the-sidebar.png)

## Widgets, a board app or a views app

[Widgets](../concepts/widgets.md) and apps work together. A widget is
one tile: a value, a list or a button, beside other tiles on Home, the
sidebar, the Context tab or the menu bar. A board app is a whole page of
those widgets with a place of its own in the sidebar. A views app is a
tool you work in: you search a list, open one item and change it.

![Three columns. A widget: a tile you glance at, on Home, the sidebar, the Context tab or the menu bar. A board app: a page of widgets with its own place in the sidebar. A views app: a list, a detail panel and buttons, from a YAML file and a command](images/widget-board-or-views.svg)

- **A widget** when one value or one button is enough, and you want it
  next to your other widgets. See [the widgets you can
  add](../concepts/widgets.md#the-widgets-you-can-add) and [the views you
  can write](../concepts/widgets.md#the-views-you-can-write).
- **A board app** when you have many widgets about one thing, such as a
  server, a project or a customer, and want them one press away. It is a
  page of Home: `devmachine apps add ops --board`, then `devmachine
  widgets add <widget> --board home --page ops`. See [a board of
  widgets](board-apps.md) and [whole pages to start
  from](../how-it-works/dashboard-widgets.md#whole-pages-to-start-from).
- **A views app** when you need to act on the data: search it, open one
  row, fill in a form, press a button that changes something. See [a
  screen drawn from YAML](views-apps.md).

## Why apps

**Your own tools, inside the app.** The things you check every day stop
being tabs lost in a browser window. They sit beside your sessions, with
the same keyboard, the same theme and the same command palette (⌘K).

**A real screen for a script.** A views screen turns a program you already
have, in any language, into a list you can search, a form with real
fields and a button that asks before it deletes. The program only reads
JSON and prints JSON. The app draws everything else, the same way in every
theme and at every text size.

**Driven by packages and the CLI.** An app is a file. You make one with
`devmachine apps add`, or a package ships it beside its widgets and
themes. A package's views screen runs the package's own commands on the
machine that has the package. Add the package to a workspace and its app
appears; nothing to install on your computer.

**On your own machines.** A views screen runs its commands on your
computer, or through the CLI on your own servers. Nothing goes through a
service of ours, and the data stays where it already is.

**Safe by design.** A views screen has a closed set of parts and no
language in it: no loops, no scripts, one comparison per condition. No
shell reads a command, so a value typed in a form can never become a
second command. A secret goes to the command on its input, never on its
command line. And the app asks you before it runs a command of yours for
the first time.

## In this section

Start here:

- [Make your first app](your-first-app.md) — a web page in the sidebar
  in one command, then change it and take it away.

How to:

- [A web page that stays logged in](web-apps.md) — profiles, the
  browser's bar, icons and order.
- [A board of widgets](board-apps.md) — a page of Home with a place of
  its own in the sidebar.
- [A screen drawn from YAML](views-apps.md) — a views screen with a list,
  a detail panel, a form and buttons, fed by a small program.
- [Long lists](long-lists.md) — read a page at a time, and search and
  filter at the source.
- [Actions that change one row](change-one-row.md) — answer with the row
  as it is now, or with the row that is gone, and nothing reads again.
- [Ship an app in a package](apps-in-a-package.md) — a screen that runs
  the package's commands on the machine that has it.

Reference:

- [The app format](app-format.md) — every key of `app.yml`, every part of
  a views screen, the JSON a command reads and prints, and the commands.
