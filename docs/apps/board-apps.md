# A board of widgets

A board app is a page of Home with a place of its own in the sidebar. Use
it for a set of widgets you want one press away: the health of a server,
the state of one project, the pull requests of one customer.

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

## Same board, two ways in

The page stays among Home's pages too. The app does not hide it there: it
is one board, reached from Home and from the sidebar.

`devmachine apps remove ops` takes the app out of the sidebar and leaves
the page and its widgets where they are.

## From a package

A package can ship a board app, with what its page starts as. See
[ship an app in a package](apps-in-a-package.md#a-board-with-a-starting-layout).
