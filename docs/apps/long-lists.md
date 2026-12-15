# Long lists

A list with a few hundred rows can be printed whole: the app keeps them
and searches them on your computer. A list with thousands of rows should
not be. Its command would print them all on every read, and every key
typed in the search field would wait on them.

Give the tab a `page_size` instead, and let the source's command answer
only what the list is asking for: one page, already searched and
filtered.

## The screen

This tab lists support tickets, fifty at a time:

```yaml
format: 1
name: tickets
title: Tickets
icon: tray.full
screen:
  kind: views
  sources:
    tickets:
      run: "bin/tickets list --search={list.search} --status={filter.status} --page={list.page} --limit={list.limit}"
      items: items
    ticket: {run: "bin/tickets show {id}"}
  tabs:
    - id: tickets
      title: Tickets
      view: list
      source: tickets
      search: true
      page_size: 50
      filters:
        - {field: status, style: segmented, options: [open, closed]}
      row:
        title: "{title}"
        detail: "{customer}"
        badges: [{text: "{status}", tones: {open: warn, closed: ok}}]
      open: ticket
  details:
    ticket:
      title: "{title}"
      source: ticket
      fields:
        - {title: Status, value: "{status}"}
        - {title: Customer, value: "{customer}", copy: true}
```

The source's `run` takes what the list is asking for:

| Text | What it is |
| --- | --- |
| `{list.search}` | the text typed in the search field |
| `{filter.<field>}` | the value chosen in that filter, empty for all |
| `{list.page}` | the page, counted from 1 |
| `{list.limit}` | the rows of one page: the tab's `page_size` |
| `{list.cursor}` | the `next` of the answer before, for a source that pages by cursor |

**Write an option and its value as one word**, as `--search={list.search}`.
An empty search is then `--search=`, which stays in its place. Written as
two words, an empty value would be left out and the next argument would
move into its place, so the CLI refuses it.

`page_size` goes up to 500. `items` names the key that holds the rows.

## The answer

The command prints an object:

```json
{"items": [{"id": "5", "title": "Ticket 5", "status": "open", "customer": "customer-5"}], "total": 800, "more": true}
```

- `items` is the page.
- `total` is how many rows match in all. The list shows it above the rows.
- `more` says whether another page follows. A source that pages by cursor
  prints `next` instead, and leaves it empty on the last page. With
  neither, a page shorter than the limit is the last.

Here is the command's `list`, in Python:

```python
import json, sys

def options(args):
    return dict(a[2:].split("=", 1) for a in args if a.startswith("--") and "=" in a)

o = options(sys.argv[2:])
rows = load_tickets()
if o.get("search"):
    rows = [t for t in rows if o["search"].lower() in t["title"].lower()]
if o.get("status"):
    rows = [t for t in rows if t["status"] == o["status"]]
page, limit = int(o.get("page") or 1), int(o.get("limit") or 50)
start = (page - 1) * limit
print(json.dumps({"items": rows[start:start + limit], "total": len(rows),
                  "more": start + limit < len(rows)}))
```

A real one hands the search, the filter and the page to its database or
its API, which is the point: the rows never all leave it.

## What the app does

- It reads the first page when the tab opens, and the next one when the
  last row comes on screen.
- It waits a quarter of a second after the last key before it searches,
  and drops the answer to a search nobody is waiting for any more.
- A source that takes `{list.search}`, or a `{filter.<field>}`, does that
  narrowing itself, and the app does not narrow the rows again. A filter
  whose options carry their own `when` is still the app's, over the rows it
  has.
- Reading the list again, after an action, asks for as many rows as the
  list holds, so it does not jump back to the top.

A tab without `page_size` and without these `{list.…}` and `{filter.…}`
texts is read whole and searched on your computer.

Here the example package's source did the search: "feed 1" is typed, and
the list shows the 13 rows the command answered with, and their count.

![A views screen with "feed 1" in its search field: 13 connectors, the rows Feed 1, Feed 10 to Feed 19, Feed 21 and Feed 31, each with a Connect button](images/long-list-search.png)

## Try it from a terminal

`devmachine apps data` takes the same request on its input:

```text
$ echo '{"list": {"search": "", "page": 2, "limit": 3}, "filter": {"status": "open"}}' | devmachine apps data tickets tickets
{"ok": true, "data": [{"id": "5", ...}, {"id": "7", ...}, {"id": "8", ...}], "total": 800, "more": true}
```

The output is shortened here. The answer carries `total`, `more` and
`next` when the source printed them.

## Next

A button on one of these rows should not read thousands of rows again:
[actions that change one row](change-one-row.md).
