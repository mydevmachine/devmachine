# Control widgets

Most widgets show something: a number, a log, a page. A control widget is
there to be pressed. Home in the app can live in its own window on a touch
display, and a row of tiles there works as a control panel.

A control is still a `source` and a `view`, written in a board or shipped
in a package like any other widget. Only the view is new.

## A button

```yaml
- id: say
  title: Say hello
  source: {kind: command, run: say, args: [hello], every: manual}
  view: {kind: button, icon: speaker.wave.2.fill, label: Say hello}
  frame: {x: 24, y: 24, w: 160, h: 160}
  size: small
```

The command is an ordinary `command` source. What makes it a button is the
view, and one rule: the source says `every: manual`.

- **Why `every: manual` is required.** A tile that says "Deploy" must run
  when somebody presses it and at no other time. A button over a command on
  a timer, or over a stream, would run by itself, so both are refused.
- **Why it is a view and not a new source.** The command already has
  everything it needs: where it runs, its timeout, and the approval a
  command written in a board waits for. A press runs it the same way the
  ▶ of a manual widget does. Nothing about running it is new.
- **What you see.** The whole widget is the tile: an icon and a label, no
  title row. `icon` is an SF Symbol name and `label` is the widget's title
  unless you set it. The corner shows the last run: running, done for a
  few seconds, or failed. A press on the failure opens the error, because
  a touch display has no pointer to hover with.
- **The answer is not thrown away.** A tile at least 150 points high shows
  the first line the command printed under its label.

## Approval

A button written in a board waits for "Allow" like any command written in
a board: see
[why a widget an agent wrote waits for you](why-an-agent-written-widget-waits.md).
The approval is about what runs, so changing the icon or the label does
not ask again.
