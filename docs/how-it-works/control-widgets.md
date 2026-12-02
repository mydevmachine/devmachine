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

## A button you have to hold

```yaml
view: {kind: button, icon: trash.fill, label: Empty trash, hold: true}
```

`hold: true` makes the tile run only after it was held for one second. It
fills from the left while it is held, and letting go early runs nothing.

- **Why.** A finger on a touch display lands in the wrong place now and
  then. For "say hello" that costs nothing. For a command that ends or
  removes something, one stray touch must not be enough.
- **Why a field and not a second view.** It is the same tile over the same
  command. Only how it is pressed changes, so it is one word in the view.

## A toggle

```yaml
- id: lamp
  title: Desk lamp
  source: {kind: command, run: lamp, args: [state], every: 10s}
  view:
    kind: toggle
    is_on: '== "on"'
    turn_on: {run: lamp, args: ["on"]}
    turn_off: {run: lamp, args: ["off"]}
```

A toggle has three commands. The source reads the state, as any widget
reads its data. The view holds the two a press can run.

- **Why the two commands live in the view.** A widget has one source, and
  the source is what it reads. What a press does is how the view behaves,
  so `turn_on` and `turn_off` sit beside `icon` and `label`. Each takes
  `run`, `args`, `shell`, `target` and `timeout`, checked with the rules of
  a command source: a value is still never part of a shell line.
- **Why not `on:` and `off:`.** YAML 1.1 reads a bare `on` as the value
  true, so a key spelled `on` does not survive every tool that touches the
  file. The rule is `is_on`, the commands `turn_on` and `turn_off`.
- **Why a press never guesses.** The tile shows what the state command
  last said. A press runs the command that leaves that state, then reads
  the state again at once. Before the first answer a press only reads the
  state: switching "the other way" from an unknown state could switch the
  wrong way.
- **The state does not have to be a command.** A `url` source that answers
  text or JSON works too. The presses are still commands.

## A slider

```yaml
- id: volume
  title: Volume
  source: {kind: command, run: volume, args: [get], every: 10s, parse: number}
  view:
    kind: slider
    min: 0
    max: 100
    step: 5
    unit: "%"
    set: {run: 'volume set "$DM_INPUT_VALUE"', shell: true}
```

A slider is a toggle with a number instead of two positions. The source
reads the value now, and `set` runs when you let go of the handle.

- **How the value reaches the command.** Never as text pasted into a shell
  line. A `set` with `shell: true` reads the environment variable
  `$DM_INPUT_VALUE`; a `set` that names a program gets the value as one
  more word after its `args`. Both are how every other value of a widget
  travels, so nothing a slider sends can be read as code.
- **Why there is no `{{value}}` template.** A template is filled when the
  widget is read, from what the board says. The value of a slider is
  chosen later, by a hand. Keeping it out of the templates keeps "what you
  approved" a fixed text.
- **Why the range is yours and not the command's.** `min`, `max` and
  `step` are in the view, and the app clamps and rounds the value to them
  before anything runs. A command never sees 140 on a slider that ends at
  100, whatever the state command printed.
- **Why it runs on release.** A drag passes through forty values to reach
  one. Running the command for each would queue forty runs on a machine
  that may be a login away.
- **The handle waits for the truth.** After a `set` that worked the app
  reads the state again at once, and the slider shows your value until that
  read answers. If the command clamps or refuses, you see what it really
  did.

## A select

```yaml
- id: fan
  title: Fan
  source: {kind: command, run: fan, args: [speed], every: 10s}
  view:
    kind: select
    options:
      - {label: "Off", value: 0, run: fan, args: ["0"]}
      - {label: Low, value: 1, run: fan, args: ["1"]}
      - {label: High, value: 2, run: fan, args: ["2"]}
```

A select is a toggle with more than two positions. The source reads which
option is the current one, and each option has its own command.

- **Why each option has a command instead of one command with a value.**
  A slider's value is a number the app can clamp. An option is a word, and
  a word handed to a command is the kind of value that goes wrong. With a
  command per option, everything that can run is written in the board and
  on the approval card, and nothing is put together at press time.
- **Why `value` is apart from `label`.** A command prints `1`; a person
  reads "Low". `value` is what the state says, `label` what the tile says.
  Without `value` the label is compared, ignoring case.
- **Why a state nobody listed marks nothing.** If the fan answers `7`, no
  option is the current one. Marking the nearest one would be a guess, and
  the next press would then look like it did nothing.
- **Why it turns into a menu.** Options side by side are quicker, so they
  are drawn that way while every one is wide enough to touch and to read.
  Twelve long names in a small frame are not, so they become one menu
  that shows the current option.
- **The mark follows the state, not the press.** After a command that
  worked the app reads the state again, and marks what it says.

## A grid of buttons

```yaml
- id: pad
  title: Pad
  source: {kind: none}
  view:
    kind: buttons
    buttons:
      - {label: Hello, icon: hand.wave, run: say, args: [hello]}
      - {label: Empty trash, icon: trash.fill, run: "rm -rf ~/.Trash/*", shell: true, hold: true}
```

- **Why `source: {kind: none}`.** Every widget has a source and a view,
  and a grid reads nothing. Picking one of its commands to be "the source"
  would make that button different from the rest for no reason. `none` says
  it plainly: nothing is read, nothing runs by itself, the view acts.
- **Why one widget and not six buttons side by side.** Six widgets are six
  frames to move and six approvals. A grid is one frame that lays its
  buttons out to fit, and one approval.
- **Each button shows its own last press**, and one command runs at a time
  per widget: a second press waits for the first.
- **An override of `every` is refused** for a grid and for a button: they
  run when pressed, and at no other time.

## A launcher

```yaml
- id: status
  title: Status page
  source: {kind: none}
  view: {kind: launcher, url: "https://example.com/status"}
```

A launcher opens a web page, a session or a workspace. It runs no command.

- **Why it never asks.** Approval is for what runs. A launcher only takes
  you where you could go by hand: a page in your browser, a session you
  could click in the sidebar.
- **Why only `http` and `https`.** An address is handed to the system to
  open. A `file:` address, or one of the many schemes that start an app
  with arguments, would make "it runs nothing" untrue. So anything but a
  web address is refused when the board is read, not when the tile is
  pressed.
- **Why no template.** A launcher names one thing. The session widget is
  the one that follows the session you are in.

## Approval

A button written in a board waits for "Allow" like any command written in
a board: see
[why a widget an agent wrote waits for you](why-an-agent-written-widget-waits.md).
The approval is about what runs, so changing the icon or the label does
not ask again.

`hold` is the exception, and it is part of what you approve. An agent that
can write the board could otherwise take the hold off a button you
approved as "held", and nothing would ask you. Removing `hold: true`, or
adding it, asks again.

A toggle is approved as a whole. The card lists the state command, the on
command and the off command, and one "Allow" covers the three.

- **Changing any one of them asks again**, and until you answer no press
  runs, not even the command that did not change. You approved a widget
  that does three things; a widget that does a different third thing is
  another widget.
- **Swapping on and off asks again**, because which press runs which
  command is part of what you approved.
- **A toggle over a `url` source waits too.** An address alone never asks,
  but its presses run commands.
- Icon, label, the `is_on` rule and `every` never ask again.

A slider is approved as a whole as well: the state command, the `set`
command and the range.

- **The value is not part of the approval.** You approve "set the volume
  to anything from 0 to 100 in steps of 5", once. If each value asked
  again, the slider would be an approval card with a handle.
- **The range is.** Widening `max` from 100 to 1000, or changing `step`,
  asks again: it changes what the command can be handed.
- Icon, label, `unit` and `every` never ask again.

A select is approved like a grid: the state command and every option,
each with its `label` at its place. Relabelling, reordering, adding or
removing an option asks again. An option's `value` never does: it changes
which option is marked, not what a press runs.

A grid is approved as a whole too, and there the words count. Each button
is approved with its `label` and its `hold`, at its place in the list.

- **Why the label is part of it.** In a grid, the label is how you know
  which command a press runs. An agent that swapped the labels of "Hello"
  and "Empty trash" would change what you run without changing a single
  command. So relabelling, reordering, adding or removing a button, or
  dropping a `hold`, asks again.
- A button's `icon` and the grid's `columns` never ask again.

## Engine

These views, the `none` source kind and `border` on the web view came
with engine 1.9. A `widget.yml` that uses one says
`requires: {engine: ">= 1.9"}`, and `packages validate` refuses one that
still lets engine 1.8 try. An older app then shows "Needs a newer app" in
the widget's place, and an older CLI says to update.

A widget written out in a board has no `requires`. An app or a CLI built
before engine 1.9 refuses a board that uses one of these, naming the view
or the kind it does not know, and keeps the last layout it could read.
