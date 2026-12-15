# A board of widgets

A board app is a page of Home with a place of its own in the sidebar. Use
it for a set of widgets you want one press away: the health of a server,
the state of one project, the pull requests of one customer.

![A board app called Status open in the macOS app: a page of Home with the machines, the clock, a summary, the agents' tokens and Claude Code's usage, and Status picked in the sidebar](images/board-app.png)

## A widget, a board app or a views app

A board app holds no new kind of thing. Every tile on it is a
[widget](../concepts/widgets.md), the same as on Home; the app only gives
the page a place in the sidebar. Pick by what you need:

- **One tile among others:** add a widget to Home, the sidebar, the
  Context tab or the menu bar. No app needed.
- **A page of tiles about one thing, one press away:** a board app.
- **A tool that changes things,** with a list to search, a panel for one
  item, forms and buttons: a [views app](views-apps.md).

![Three columns. A widget: a tile you glance at, on Home, the sidebar, the Context tab or the menu bar. A board app: a page of widgets with its own place in the sidebar. A views app: a list, a detail panel and buttons, from a YAML file and a command](images/widget-board-or-views.svg)

## Make one

```text
$ devmachine apps add ops --title Ops --board --icon chart.bar
added ops: board home/ops
its page is empty: devmachine widgets add <package/widget> --board home --page ops
```

The app opens the page of Home named after it, `ops`. `--page` names
another, such as a page you already have:

```text
devmachine apps add ops --board --page monitoring
```

## Fill it

The page is a board like any other, kept in
`<config>/boards/home/<page>.yml`. Everything that edits a page of Home
edits it:

```text
devmachine widgets list
devmachine widgets add devmachine-app/clock --board home --page ops
```

You can also edit it in the app, or ask your coding agent with the
`edit-devmachine-boards` skill. See [widgets](../concepts/widgets.md) and
[the widget format](../reference/widget-format.md).

To start from a whole page, copy one of the [pages to start
from](../how-it-works/dashboard-widgets.md#whole-pages-to-start-from):
a server, one project or your coding agents. Or ask your coding agent to
write one, as in [ask for a dashboard of a
server](../guides/ask-for-a-server-dashboard.md) and [ask for a dashboard
of your project](../guides/ask-for-a-project-dashboard.md), and then give
its page a place in the sidebar with `--page`.

## Same board, two ways in

The page stays among Home's pages too. The app does not hide it there: it
is one board, reached from Home and from the sidebar. See [Home has
pages](../how-it-works/home-has-pages.md).

`devmachine apps remove ops` takes the app out of the sidebar and leaves
the page and its widgets where they are.

## From a package

A package can ship a board app, with what its page starts as. See
[ship an app in a package](apps-in-a-package.md#a-board-with-a-starting-layout).
