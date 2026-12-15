# A screen drawn from YAML

A views app is a screen the macOS app draws itself: tabs, lists, a detail
panel, forms and buttons. You describe it in one YAML file. Its data comes
from a command that prints JSON, and each button runs a command. There is
no web page, no server and no front end.

![A views screen called Hub in the macOS app: tabs, a search field, two filters, rows grouped under headings with badges and buttons, and a detail panel for the row Tracker with its status, address and token](images/views-app.png)

That is the screen of the CLI's example package, a hub of connectors.
Every part of it comes from one YAML file and the JSON a command prints.

This page builds a notes app: a list you can search and filter, a panel
for one note, a form to add one, and a button to remove one. It takes one
file for the screen and one small program for the data.

## How a views screen works

A screen does two things with a program, and nothing else:

- It reads a **source**: it runs a command, and the command prints JSON,
  a list of objects or one object.
- It runs an **action**: a button runs a command, which reads one JSON
  object on its input and prints one JSON object as its answer.

Everything you see is drawn by the app from the file: the same controls,
theme and text size as the rest of the app. The program decides
everything else: what is in the list, whether a title is taken, what a
button did.

![Reading: apps/notes.yml names the source notes, which runs bin/notes list; the command prints a JSON list, and the app draws one row per object. Acting: a form's Add button runs bin/notes add, which reads the values as JSON on its input and prints ok, a message and the sources to refresh; the app says the message and reads the source again](images/views-data-flow.svg)

## 1. The program

Put this in your configuration folder as `bin/notes`, and make it
executable with `chmod +x bin/notes`. Any language works; this one is
Python.

```python
#!/usr/bin/env python3
import json, os, sys, uuid

FILE = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "notes.json")

def load():
    try:
        with open(FILE) as f:
            return json.load(f)
    except OSError:
        return []

def save(notes):
    with open(FILE, "w") as f:
        json.dump(notes, f, indent=2)

command = sys.argv[1]
notes = load()

if command == "list":
    print(json.dumps(notes))
elif command == "add":
    values = json.load(sys.stdin)["values"]
    if any(n["title"] == values["title"] for n in notes):
        print(json.dumps({"ok": False, "errors": {"title": "There is already a note with that title."}}))
    else:
        notes.append({"id": uuid.uuid4().hex[:8], "title": values["title"],
                      "kind": values.get("kind", "idea"), "body": values.get("body", "")})
        save(notes)
        print(json.dumps({"ok": True, "message": "Added.", "refresh": ["notes"]}))
elif command == "remove":
    save([n for n in notes if n["id"] != sys.argv[2]])
    print(json.dumps({"ok": True, "refresh": ["notes"]}))
```

Three things to notice:

- `list` prints a list of objects, and each has an `id`.
- `add` reads the form on its input, never from its arguments.
- The program, not the screen, decides that a title is taken. It answers
  `ok: false` with an error for that field, and the form shows the message
  under it, as here in the example package:

![A form called New key, with the label laptop and the message "There is already a key called laptop." under it in red, and "That key was not made." above the buttons](images/views-form-errors.png)

## 2. The screen

Save this as `<config>/apps/notes.yml`:

```yaml
format: 1
name: notes
title: Notes
icon: note.text
screen:
  kind: views
  sources:
    notes: {run: "bin/notes list"}
  tabs:
    - id: notes
      title: Notes
      view: list
      source: notes
      search: true
      filters:
        - {field: kind, options: [idea, todo]}
      row:
        title: "{title}"
        detail: "{body}"
        badges: [{text: "{kind}", tones: {todo: warn, idea: info}}]
      open: note
      empty: {title: No notes yet, detail: Add the first one.}
      actions:
        primary: {title: New note, style: primary, icon: plus, open: add}
        row:
          - {title: Copy, icon: doc.on.doc, copy: "{title}"}
          - {title: Remove, style: destructive, run: "bin/notes remove {id}", confirm: true}
  details:
    note:
      title: "{title}"
      fields:
        - {title: Kind, value: "{kind}"}
        - {title: Note, value: "{body}", copy: true}
      actions:
        - title: Remove
          style: destructive
          run: "bin/notes remove {id}"
          confirm: {title: "Remove {title}?", destructive: true}
  forms:
    add:
      title: New note
      steps:
        - fields:
            - {id: title, title: Title, type: text, required: true}
            - {id: kind, title: Kind, type: select, options: [idea, todo], default: idea}
            - {id: body, title: Note, type: textarea, placeholder: "Anything you want to remember"}
      submit: {title: Add, run: "bin/notes add"}
```

What each part does:

- **`sources`** names the commands the screen reads. `notes` runs
  `bin/notes list`.
- **The tab** draws the `notes` source as a list. `search: true` adds a
  search field. The filter offers the values of `kind`. Each row shows
  `{title}`, `{body}` and a coloured badge for `{kind}`.
- **`open: note`** opens the `note` detail panel when you press a row. It
  shows the row's fields, with a button to copy the note.
- **`actions.primary`** is the button at the top right: it opens the `add`
  form. **`actions.row`** are each row's buttons.
- **The form** is a sheet with three fields. `required` is the one rule
  the app checks by itself. The last button runs `bin/notes add`, with the
  values on its input.

`{title}` is a field of the item at hand: the row, or the item a panel or
a form was opened on.

## 3. How the commands run

`run` is a list of words, not a shell line. `bin/notes remove {id}` runs
`bin/notes` with two arguments, whatever the id holds: a value with a
space or a quote in it stays one argument and never becomes a second
command. A value that starts with a dash is refused, unless the screen
wrote the dash itself (`--id={id}`).

One of your own apps runs its commands on this computer, in the
configuration folder. That is why `bin/notes` is found. A package's app
runs its package's commands on the machine that has the package: see
[ship an app in a package](apps-in-a-package.md).

Because the screen runs programs of yours, the macOS app asks before it
runs any of them the first time, the way it does for a widget that runs a
command. It asks again when a command in the file changes.

## 4. Try it from a terminal

The app draws the screen through two commands, and you can run them too:

```text
$ devmachine apps list
notes  (config)  Notes
  views  sidebar  order 0  available

$ devmachine apps data notes notes </dev/null
{"ok": true, "data": []}

$ echo '{"values": {"title": "Buy milk", "kind": "todo"}}' | devmachine apps run notes forms.add.submit
{"ok": true, "message": "Added.", "refresh": ["notes"]}

$ echo '{"values": {"title": "Buy milk"}}' | devmachine apps run notes forms.add.submit
{"ok": false, "errors": {"title": "There is already a note with that title."}}
```

The output is shortened here: the CLI prints the same JSON over several
lines. An action is named by where it is written: `tabs.<id>.primary`,
`tabs.<id>.row.<n>`, `details.<name>.<n>` or `forms.<name>.submit`,
counting from 0.

A mistake in the file is listed by `devmachine apps list` as a problem,
with its line and the key it is about:

```text
problem: /Users/alice/.config/devmachine/apps/notes.yml:14: screen.tabs[0].serach: unknown key: it takes id, title, badge, view, source, search, filters, page_size, group, row, open, empty, fields, actions
```

## 5. Open it

Notes is in the sidebar as soon as the file reads. Press it, allow its
commands, and add a note.

## The buttons

An action does exactly one thing: `run` a command, `open` a form or a
detail panel, open a `url` in the browser, `copy` text, or `refresh`
sources.

- **On a row**, the first action with `style: primary` whose `when` holds
  is a filled button on the row. The others are in the row's menu. When
  only one other action is left, the row shows it as its icon instead of a
  menu, so give that action an `icon`.
- **`when`** offers an action only while a condition holds:
  `{title: Done, run: "bin/notes done {id}", when: "kind == todo"}`.
  A condition is one comparison: `field == value`, `field != value` or
  `field in [a, b]`.
- **`confirm`** asks first: `true`, or `{title, detail, destructive}`.
- **The answer** decides what happens next. `message` is said to you,
  `refresh` names the sources to read again, `url` is opened in the
  browser, and `result` is shown once in a panel, such as a new key that is
  never shown again.

## Forms with more than one step

![A form called Configure Tracker: a required label, an address, a secret API token kept on the machine, a scope to pick, groups to choose, a toggle and a note](images/views-form.png)

A form is a sheet of steps, in order. A step is one of:

- **`fields`**: fields written in the file. The types are `text`,
  `secret`, `select`, `multi-select`, `toggle`, `url` and `textarea`.
- **`fields_from`**: a source that prints `{"fields": [...]}`, for fields
  only the program knows.
- **`pick`**: choose one item of a source, with a search when it is long.
  What was picked is then the item a plain `{field}` reads, and the row the
  form was opened on is still `{item.field}`.
- **`note`**: text to read before going on. With a `source`, it is filled
  from what that command prints, as `{step.field}`.

A step with a `when` is skipped unless it holds. A later step can depend
on an earlier field: a source may take `{form.<id>}`.

A `secret` field never goes in an argument. A form's values travel to the
command on its input, and `{form.<id>}` of a secret field in a `run` is
refused. The app keeps a secret only until the command answers.

**Waiting for the browser.** Give a form's `submit` an `await` for work
that ends in a browser, such as signing in. The command answers with a
`url`, the app opens it, and the sheet runs a second command every few
seconds until its `until` holds or the time is up:

```yaml
submit:
  title: Sign in
  run: "bin/accounts sign-in {id}"
  await: {run: "bin/accounts status {id}", until: "status == signed-in", every: 3s, timeout: 5m}
```

## More than one tab

A screen with one tab draws no tab bar. Add tabs for more lists, or a tab
with `view: detail` that shows the fields of one item. A tab's `badge`
shows a count on the tab: the items of a source, or those a `when` holds
for.

## Where to go from here

- A page of widgets instead of a tool: [a board of
  widgets](board-apps.md), and [widgets](../concepts/widgets.md) for what
  a widget can show.
- Lists with thousands of rows: [long lists](long-lists.md).
- A button that changes one row without reading the list again:
  [actions that change one row](change-one-row.md).
- Every key, every part and the JSON a command reads and prints: [the app
  format](app-format.md#views).
- `devmachine apps schema` prints the same as text, and `--json` as data.
  It is what a coding agent reads to write an app for you.
