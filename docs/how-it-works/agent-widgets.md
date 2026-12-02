# Agent widgets

The app already knows what your coding agents are doing: its All in one
page reads every agent session's screen and shows the ones that wait for
you. The agent widgets put that on Home, where a second display can show it
all day.

They are app widgets: `source: {kind: provider, name: app/<name>}` with an
`app.<name>` view the app draws itself. The CLI runs nothing for them. Its
part is the contract, which names each provider and view so a `widget.yml`
or a board that uses one validates.

| Widget | Provider and view | Grows | What it shows |
| --- | --- | --- | --- |
| `devmachine-app/agent-approvals` | `app/agent-approvals`, `app.agent-approvals` | yes | The sessions waiting for you, oldest first, with their options to answer |
| `devmachine-app/agent-sessions` | `app/agent-sessions`, `app.agent-sessions` | yes | Every agent session with its state: waiting for you, working, turn ended or idle |
| `devmachine-app/agent-usage-summary` | `app/agent-usage-summary`, `app.agent-usage-summary` | no | Tokens across your coding agents: today, the last seven days, per agent and per model |
| `devmachine-app/scheduled-tasks` | `app/scheduled-tasks`, `app.scheduled-tasks` | yes | Each scheduled task: when it runs next and how its last run ended |
| `devmachine-app/quick-prompt` | `app/quick-prompt`, `app.quick-prompt` | no | A field that sends one prompt to a coding agent as a new chat, and where the answer went |
| `devmachine-app/pull-request-checks` | `app/pull-request-checks`, `app.pull-request-checks` | yes | Each open pull request with the state of its checks, the failing ones first |

Each view is drawn on Home only (`layouts: [canvas]`).

## Why the app can add one before the CLI knows it

A board entry for one of these is a typed entry:

```yaml
- id: approvals
  type: devmachine-app/agent-approvals
  frame: {x: 24, y: 24, w: 320}
  size: auto
```

The app carries its own definition of each agent widget and lists them in
Home's gallery, so a CLI or a packages release that does not list them yet
never blocks one. Once the packages release has the widget, the catalog's
entry is the one used.

- **Why a typed entry and not one written out in the board.** A type the
  CLI does not know is not a problem in a board: `widgets validate` leaves
  it alone, and so does every command that edits the file. An entry
  written out with `source: {kind: provider, name: app/agent-approvals}`
  would be refused by a CLI whose contract lacks that provider, and one
  refused entry makes the whole board invalid for `widgets add`, `move`
  and `set`.
- **They need engine 1.9.** The `widget.yml` of each one says
  `requires: {engine: ">= 1.9"}`. An app on engine 1.8 shows "Needs a
  newer app" in its place, and a CLI on engine 1.8 lists it as a problem
  that says to update.

## Why answering takes two taps

The approvals widget shows what a session asks and one button per option.
A press types that option's number into the session, the same way the All
in one page answers.

Home can sit on a touch display, and a stray touch there must not let an
agent run something. So an option goes out on one tap only when it plainly
refuses (its label starts with "no", "cancel", "deny", "skip" and the like,
and names no action) or when it is the option that opens a text input,
which sends nothing by itself. Every other option is armed by the first tap
and sent only by a tap on a separate Confirm button, between 0.6 and 8
seconds later.

- **Why not confirm only the options that grant permission.** The app reads
  the agent's screen as text. It can tell that "No" refuses; it cannot
  prove that "Use the staging database" is harmless. When in doubt it
  confirms.
- **Why Confirm is another button.** Two taps on the same spot are what a
  stray touch looks like. A second tap on the armed option does nothing.
- **Why a turn that ended has no buttons.** It asks in prose and expects
  prose back. A press on the row opens the session in the main window.

## Why the sessions widget has four states

An agent's screen says one of three things: it works, it asks, or it does
neither. A turn that ended is split in two. One that ends on a question
waits for you and is listed first; one that only reports is "Turn ended",
done but not asking. That is the rule the approvals widget and the All in
one page use to decide what is a card, so the count of waiting sessions is
the same everywhere.

## Why the tokens widget shows no cost

`devmachine-app/usage` is one coding agent's card: its limit windows, how
full each is and when it resets. The tokens widget is its small companion.
It adds the token counts of every agent into two numbers, today and the
last seven days, and lists the agents and models under them when the frame
has room.

- **Why tokens and not money.** The app reads token counts from each
  agent. It has no prices, and a subscription has no price per token at
  all. A cost made up from a price list would be wrong for most people, so
  the widget shows none.
- **Why "7 days" and not "this week".** The counts are the seven days that
  end today, which is the window the agents' own numbers cover. A calendar
  week would be nearly empty every Monday.
- **Why models are missing for some agents.** Only an agent that reports
  tokens per model has rows there.

## Why the scheduled tasks widget asks so rarely

The widget shows what `devmachine scheduled list` answers: each task, when
it runs next, and its last run. That command asks every workspace, and
each one is a login.

- **Why `every` is 5m, and why a shorter one changes little.** A task's
  next run moves only when it runs. The app also holds the read back to
  once a minute whatever the board says, counted from the last attempt, so
  a workspace that does not answer is not asked faster.
- **Why it stops while a machine refuses your login.** A refused login
  counts toward a ban of your address on that machine. The app asks again
  only when you press Refresh.
- **Why there is no run history.** The list carries one last run per task.
  The rest lives in Schedule, which a press on a row opens.

## Why the quick prompt is not a `prompt` widget

A `prompt` source runs a coding agent on a schedule or on ▶ and draws its
answer in the card. Its prompt is written in the board, which is why it
waits for approval. The quick prompt is the other way round: the prompt is
whatever you type, and the answer is a chat.

- **Why it sends a chat.** `devmachine chat` already knows where a
  conversation runs, which agent answers and where it is kept. A prompt
  sent from Home lands in Chats like one sent from a terminal with `chat
  send`, so you can read on, or continue it, there. The widget only shows
  its start and says which agent and which place got it.
- **Why every send is a new chat.** A widget that kept one conversation
  would have to show it, and that is what Chats is for.
- **Why it never asks for approval.** Nothing in the board runs: the board
  holds no prompt and no command. What is sent is typed by the person at
  the keyboard, the same as in Chats.
- **Why it is not the Ask widget.** `devmachine-app/ask` asks about the
  session selected in the app and needs `context.session`, which only the
  Context tab gives. Home has no session.

## Why there is a second pull request widget

`devmachine-app/pull-requests-panel` already lists your open pull requests
on Home. `devmachine-app/pull-request-checks` shows the same pull requests
and asks a different question: is anything red?

- **Why it is not a copy.** The panel is the menu bar's tab: grouped the
  way GitHub stacks them, with an owner to pick, and it needs a large
  frame. The checks widget sorts by the state of the checks (failing,
  then running, then none, then passing), counts each state on top, and
  still says "2 failing" in the smallest frame. One is for reading your
  pull requests, the other for a corner of a control panel.
- **Why it opens no connection of its own.** The app already asks GitHub
  for your pull requests once a minute, for the menu bar. The widget reads
  that list. Adding it to Home costs no request.
- **Why one state per pull request and not one row per check.** The list
  the app keeps carries the checks rolled up into one state. The widget
  shows what is known; a press on a row opens the pull request, where
  every check is.
- **Why "no checks" is its own state.** A pull request with no checks is
  not passing. It is sorted before the passing ones and drawn in its own
  way, so green always means something ran and passed.

## Why the session widgets read only while you can see them

Reading agent screens costs one login per remote workspace on every read.
A widget counts as a viewer only while it is drawn on the Home page in
front: a page you turned away from, or a minimized widget, reads nothing.
With no widget and no All in one page on screen, the app's island setting
decides whether anything is read at all.
