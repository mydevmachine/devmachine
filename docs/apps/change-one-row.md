# Actions that change one row

After a button runs, the app reads the sources on screen again, unless the
answer names others in `refresh`. For a short list that is fine. For a
[long list](long-lists.md) it is slow: closing one ticket should not read
a thousand.

So an action can answer with the one row it changed, and the list changes
that row in place.

## Answer with the row as it is now

```yaml
actions:
  row:
    - {title: Close, style: primary, icon: checkmark, run: "bin/tickets close {id}", when: "status == open"}
```

```python
elif command == "close":
    ticket = find(args[0])
    ticket["status"] = "closed"
    save()
    print(json.dumps({"ok": True, "message": "Closed.", "item": ticket}))
```

The list replaces the row with the same `id`, where it is. An open detail
panel of that row shows the new values too. The `when` on Close no longer
holds, so the button goes from that row.

## Answer with the row that is gone

```yaml
    - {title: Delete, style: destructive, icon: trash, run: "bin/tickets delete {id}", confirm: true}
```

```python
elif command == "delete":
    delete(args[0])
    print(json.dumps({"ok": True, "removed": args[0]}))
```

`removed` is the `id` of the row. The list drops it, in place, and the
count above the list goes down by one. A detail panel open on that row
closes.

Here the row has Close as its button and one other action, Delete, so the
row shows Delete as its `trash` icon beside the button, with no menu.

## Reading more, when you need it

Nothing is read again after an answer with `item` or `removed`, unless the
answer also names sources in `refresh`. Name one when the action changed
something else on screen as well:

```json
{"ok": true, "item": {"id": "5", "title": "Ticket 5", "status": "closed", "customer": "customer-5"}, "refresh": ["counts"]}
```

Send back the whole row, as the source would print it, not only the
fields that changed: the list puts it in place of the old one.

## Try it from a terminal

```text
$ echo '{"item": {"id": "4"}}' | devmachine apps run tickets tabs.tickets.row.0
{"ok": true, "message": "Closed.", "item": {"id": "4", "status": "closed", ...}}

$ echo '{"item": {"id": "4"}}' | devmachine apps run tickets tabs.tickets.row.1
{"ok": true, "removed": "4"}
```

The output is shortened here. The same answers work from a detail
panel's buttons.
