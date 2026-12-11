---
description: "Put a screen of your own in the Mac app's sidebar without writing an app: a list, a form and buttons described in one YAML file, fed by a small program that prints JSON."
category: Mac app
minutes: 15
level: Intermediate
needs:
  - "Devmachine for Mac"
  - "Python 3 on your computer"
related:
  - ask-for-a-project-dashboard.md
  - ask-for-a-server-dashboard.md
---
# Build an app

An app is a place of its own in the macOS app's sidebar. This guide builds
one that the app draws itself, from a file: a list of notes with a form to
add one and a button to remove one. There is no web page and no server. The
screen is described in YAML, and its data comes from a command that prints
JSON.

It takes one file for the screen and one small program for the data.

## 1. The program

A views screen only ever does two things with a program: it reads a
**source**, which prints JSON, and it runs an **action**, which reads JSON
on its input and prints an answer. Put this in your configuration folder as
`bin/notes`, and make it executable (`chmod +x bin/notes`):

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
        notes.append({"id": uuid.uuid4().hex[:8], "title": values["title"], "kind": values.get("kind", "idea")})
        save(notes)
        print(json.dumps({"ok": True, "message": "Added.", "refresh": ["notes"]}))
elif command == "remove":
    save([n for n in notes if n["id"] != sys.argv[2]])
    print(json.dumps({"ok": True, "refresh": ["notes"]}))
```

Three things to notice. `list` prints a list of objects, each with an `id`.
`add` reads the form on its input, never from its arguments. And it is the
program that decides a title is taken: it answers `ok: false` with an error
for that field, and the form shows the message under it.

## 2. The screen

`<config>/apps/notes.yml`:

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
        badges: [{text: "{kind}", tones: {todo: warn, idea: info}}]
      empty: {title: No notes yet, detail: Add the first one.}
      actions:
        primary: {title: New note, style: primary, open: add}
        row:
          - {title: Remove, style: destructive, run: "bin/notes remove {id}", confirm: true}
  forms:
    add:
      title: New note
      steps:
        - fields:
            - {id: title, title: Title, type: text, required: true}
            - {id: kind, title: Kind, type: select, options: [idea, todo], default: idea}
      submit: {title: Add, run: "bin/notes add"}
```

`run` is words, not a shell line: `bin/notes remove {id}` runs `bin/notes`
with two arguments, whatever the id holds. A program of one of your own apps
runs on this computer, in the configuration folder, which is why `bin/notes`
is found.

## 3. Try it from a terminal

The app draws the screen through two commands, and so can you:

```text
$ devmachine apps list
notes  (config)  Notes
  views  sidebar  order 0  available

$ devmachine apps data notes notes
{"ok": true, "data": []}

$ echo '{"values": {"title": "Buy milk", "kind": "todo"}}' | devmachine apps run notes forms.add.submit
{"ok": true, "message": "Added.", "refresh": ["notes"]}

$ echo '{"values": {"title": "Buy milk"}}' | devmachine apps run notes forms.add.submit
{"ok": false, "errors": {"title": "There is already a note with that title."}}
```

A mistake in the file is reported by `devmachine apps list` as a problem,
with the line and the key it is about.

## 4. Open it

The app lists Notes in its sidebar once the file reads. Because the screen
runs a program of yours, the app asks before the first run of each command,
the way it does for a widget that runs one.

## Where to go from here

- Every part a screen can have, the conditions a `when` takes, and the JSON
  a command reads and prints: [the app format](../reference/app-format.md#views).
- `devmachine apps schema` prints the same as text, and `--json` as data.
  It is what an agent reads to write an app for you.
- A package ships a screen the same way, in `apps/<name>/app.yml`, with
  `run` naming commands of its `entrypoint`. Those run on the machine that
  has the package: [the package format](../reference/package-format.md#apps).
- A flow that ends in the browser, such as a sign-in: give the form's
  `submit` an `await`. The example package in
  `internal/apps/testdata/packages/acme-hub` does it.
