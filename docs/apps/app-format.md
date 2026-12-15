# The app format

An app is a named place in the macOS app: it may sit in the sidebar, the
column of icons at the window's left edge, after Home, Sessions and the
other built-in places, and it opens one screen that
fills the page. The screen is a web page that stays logged in, a board of
widgets, or a screen the app draws itself from a description: tabs, lists,
forms and buttons, fed by commands. A web page and a board run nothing. A
views screen runs the commands it names, and only those.

There are two ways to have one. You add your own with `devmachine apps
add`, and a package can carry some, the same way a package carries widgets
and themes.

```text
devmachine apps add chat --title Chat --url https://chat.example.com --icon bubble.left.and.bubble.right
devmachine apps add monitoring --board --icon chart.bar
devmachine apps list
```

![A sidebar with Home, Sessions and the other built-in places, then three apps: Chat opens a web page, Status opens a board of widgets, and Notes opens a views screen with a list, a detail panel and buttons](images/what-an-app-is.svg)

## Where an app lives

Your own apps are in your configuration, one file each:

```text
<config>/apps/<name>.yml
```

`devmachine apps add`, `edit` and `remove` write there, and commit the
change when the configuration is a git repository. Writing the file by
hand works too.

A package names a folder in its `package.yml`:

```yaml
apps: apps
```

Each folder directly inside it that holds an `app.yml` is one app, called
`<package>/<folder>`. A folder without an `app.yml` is ignored, and a link
is refused: an app has to stay inside its package.

```text
acme-desk/
  package.yml
  tasks/main.yml
  apps/
    console/app.yml
    status/app.yml
    status/board.yml
```

## A whole app

A web page:

```yaml
format: 1
name: chat
title: Chat
summary: The team chat, signed in once.
icon: bubble.left.and.bubble.right
sidebar: true
order: 10
screen:
  kind: web
  url: https://chat.example.com
  profile: 0b9d6a1e-6f0c-4c58-9d5e-2f1a7c3b4d5e
```

A board:

```yaml
format: 1
name: monitoring
title: Monitoring
icon: chart.bar
screen:
  kind: board
  page: monitoring
```

## The keys

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `format` | number | yes | — | the shape of this file; this CLI reads format 1 |
| `name` | string | yes | — | the app's name, which is its file or folder name |
| `title` | string | yes | — | what the sidebar and the command palette call it |
| `summary` | string | no | — | one line saying what it is for |
| `icon` | string | no | — | an SF Symbol name; left out, the app finds its own |
| `sidebar` | boolean | no | true | whether it sits in the sidebar; off, it opens from the command palette |
| `order` | number | no | 0 | its place among the apps in the sidebar, lowest first; a tie goes by title |
| `screen` | mapping | yes | — | the one screen it opens |

A name is lower case letters, digits and dashes, starts with a letter and
is at most 32 long. A title is at most 40 characters; the sidebar has room
for about eight before it shrinks the text. `order` goes from 0 to 9999.
The apps always come after the built-in places, whatever their order.

**An app with no `icon` finds its own.** A web app is drawn with the
favicon of its site: the macOS app fetches it once, keeps it on disk and
looks again after a week. Until it arrives, and for a site that has none
or for a board, the app is a tile with the initials of its title. Nothing
in the sidebar waits for the network.

Write `icon` to choose instead. It is the name of an
[SF Symbol](https://developer.apple.com/sf-symbols/), such as `globe` or
`chart.bar`, and it wins over the favicon. The CLI checks only how the
name is written; a name macOS does not have is drawn as the tile.
`devmachine apps edit <name> --icon ""` takes the choice back out.

`sidebar` was first called `rail`. A file written with `rail`, and the
`--rail` flag, still work; `devmachine apps edit` writes the file back with
`sidebar`. Writing both is a problem.

An unknown key is a problem, not something skipped. A typo in `sidebar`
would otherwise leave an app in the sidebar that somebody meant to hide.

## The screens

`screen.kind` chooses what the app opens, and decides which other keys
`screen` takes.

### `web`

| Key | Type | Required | What it is |
| --- | --- | --- | --- |
| `url` | string | yes | the `https://` or `http://` address it opens on |
| `profile` | string | no | the UUID its cookies and storage are kept under |
| `chrome` | boolean | no | whether the page is drawn under an address bar |

The page fills the app's centre, with back, forward and reload above it.
A link followed inside the page stays in the app.

**Every web app has a profile of its own.** Its cookies, local storage and
cache are kept under that UUID, on disk, apart from every other app and
from the web widgets and previews, which keep nothing. That is what keeps
you logged in across restarts of the app, and what lets two apps be signed
in to the same site as two different people.

`devmachine apps add` makes the UUID and writes it. Changing the `url`
keeps it, so moving an app to another address does not log it out. A
package's app writes no `profile`: the CLI derives one from the app's full
name, the same on every run, so each person who installs the package gets
a login of their own without the package inventing an identity.

Removing an app removes its profile: the macOS app deletes the cookies
and storage of a profile that no listed app uses any more.

**`chrome` says whether the page has a browser's bar above it**: back,
forward, reload and the address. One of your own apps has it unless the
file says `chrome: false` (`devmachine apps edit <name> --chrome=false`). A
package's app is the page alone unless it says `chrome: true`: a package
ships a screen, not a browser. Without the bar a page that fails to load
still offers "Try again", and the trackpad still goes back and forward.

An address with a user or a password in it is refused. The file is in a
git repository, and that is not where a password goes: sign in on the
page.

### `board`

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `page` | string | no | the app's name | the page of Home it opens |

**A board app is a page of Home with a place of its own.** Its widgets
are in `<config>/boards/home/<page>.yml`, a board like any other
([the widget format](../reference/widget-format.md)), so everything that edits a page
of Home edits it:

```text
devmachine widgets add devmachine-app/clock --board home --page monitoring
```

The page also stays among Home's own pages. An app does not hide it
there: it is the same board, reached two ways.

For a package's app the default page is `<package>-<app>`, so two
packages never land on the same one. A package can ship what the page
starts as, in a `board.yml` beside its `app.yml`, written as a board with
`surface: home`. The macOS app copies it to the page the first time the
app is opened and the page has no file yet. After that the page is yours:
a later version of the package does not overwrite what you moved.

`packages validate` checks the shape of that `board.yml`. It does not
check that the widgets it names exist: a package is validated alone,
without the catalog its board draws from. A widget the app cannot resolve
says so in its own frame.

### `views`

A screen the macOS app draws itself, with its own lists, buttons, sheets,
fonts and theme, from a description. There is no web page behind it and no
sign-in of its own: every piece of data and every button goes through the
`devmachine` CLI, which runs a command and reads the JSON it prints.

```yaml
format: 1
name: tickets
title: Tickets
screen:
  kind: views
  sources:
    tickets: {run: "bin/tickets list", every: 60s}
    replies: {run: "bin/tickets replies {id}"}
  tabs:
    - id: tickets
      title: Tickets
      view: list
      source: tickets
      search: true
      filters:
        - field: status
          options: [{value: open, title: Open}, {value: closed, title: Closed}]
      row:
        title: "{title}"
        detail: "{customer}"
        badges: [{text: "{status}", tones: {open: warn, closed: ok}}]
      open: ticket
      actions:
        primary: {title: New ticket, style: primary, open: new-ticket}
        row:
          - {title: Close, style: primary, run: "bin/tickets close {id}", when: "status == open"}
          - {title: Reopen, style: primary, run: "bin/tickets reopen {id}", when: "status == closed"}
          - {title: Delete, style: destructive, icon: trash, run: "bin/tickets delete {id}", confirm: true}
  details:
    ticket:
      title: "{title}"
      fields:
        - {title: Customer, value: "{customer}", copy: true}
        - {title: Status, value: "{status}"}
      lists:
        - {title: Replies, source: replies, row: {title: "{text}", detail: "{author}"}}
  forms:
    new-ticket:
      title: New ticket
      steps:
        - fields:
            - {id: title, title: Title, type: text, required: true}
            - {id: customer, title: Customer, type: text}
      submit: {title: Open ticket, run: "bin/tickets new"}
```

The guides in this section build such screens step by step, starting
with [a screen drawn from YAML](views-apps.md). A package that uses every
part is in the CLI's repository, at `internal/apps/testdata/packages/acme-hub`.

**The set of parts is closed.** A screen is tabs; a tab is a list or the
fields of one item; a row has a title, a line of detail, an icon, badges and
buttons; a button runs a command, opens a form or a detail panel, opens an
address, copies text or reads sources again. That is all, and it is the
point: the app can draw every one of them well, in every theme and at every
text size, and a screen that needs something else is a `web` screen. A new
part comes with a new `format`.

**There is no language in it.** Text takes `{field}`, and a `when` is one
comparison. There are no loops, no functions and no arithmetic. Anything
that needs deciding is decided by the command, which answers in JSON.

**Where the commands run.** In a package, `run` is a command of the
package's `entrypoint`, run on the machine or workspace that has the
package, the way `devmachine run --package` runs it. Every command a screen
names has to be in the package's `commands`, and `packages validate` says
so when one is not. In one of your own apps, `run` is a program on this
computer, started in your configuration folder. Either way no shell reads
the line: it is split into words first, and each `{field}` is put into its
word afterwards, so a value with a space or a quote in it stays one
argument and can never become a second command. A value cannot become an
option either: one that starts with a dash is refused unless the screen
wrote the dash (`--id={id}`). An empty one is left out when it is the last
argument, and refused when another follows it, which would move into its
place.

**One of your own apps runs your own commands**, so the macOS app asks
before the first run of each, exactly as it does for a widget that runs a
command, and again when the command changes.

**A row's button.** A row action with `style: primary` is drawn as a
button on the row itself: the first one whose `when` holds. So a list of
tickets can say "Close" on one row and "Reopen" on the next, with nothing
hidden. The other actions are in the row's menu. When only one other
action is left, the row draws it as its icon instead of a menu, so give it
an `icon`.

**A form is a sheet of steps.** A step is a `pick` from a source, `fields`,
or a `note` to read; a step whose `when` does not hold is skipped. A form
opened from a row has that row as its item, so it needs no pick. The last
step's button is `submit`. With `await`, the sheet then waits: the command
answers with a `url`, the app opens it in the browser, and it runs the
second command every few seconds until `until` holds or the time is up. That
is a sign-in finished in the browser, with the sheet saying so when it is
done.

**Which item a `{field}` means.** A form opened on a row has that row as
its item. A `pick` step makes what was chosen the item a plain `{field}`
reads from then on, and the row is still there as `{item.field}`; what was
picked is also `{pick.field}`. So a form opened on a team can pick a
person and send both: `run: "add {item.id} {pick.id}"`.

**A later step can depend on an earlier field.** A source may take
`{form.id}`: a `fields_from` or a `pick` further on is read with what was
typed so far. A secret is never sent to a source.

**A note can say what a command knows.** A note step with a `source` reads
it when the step opens and fills `{step.field}` from the one object it
prints: an address to paste somewhere, the name of the account in use.

**A detail panel can hold short lists** (`lists`): what a source prints
for the panel's item, such as the replies to a ticket. Their rows are read, not
pressed.

**A filter can be a row of buttons.** With `style: segmented` it is drawn
as one control, and each option may carry its own `when`, so one filter can
say Open, Mine and Closed though those are two fields.

**A long list is read a page at a time.** A list that holds thousands of
rows should not print them all, nor be searched on your computer. Give the
tab a `page_size`, and let the source's command take what the list is
asking for:

```yaml
sources:
  tickets:
    run: "bin/tickets list --search={list.search} --status={filter.status} --page={list.page} --limit={list.limit}"
    items: items
tabs:
  - id: tickets
    source: tickets
    search: true
    page_size: 50
```

`{list.search}` is the text typed, `{filter.<field>}` the value chosen in
that filter (empty for all), `{list.page}` the page counted from 1 and
`{list.limit}` the rows of one page; `{list.cursor}` is the `next` of the
answer before, for a source that pages by cursor. Write an option and its
value as one word, as above: an empty value then stays in its place. The
source answers with an object:

```json
{"items": [{"id": "5"}], "total": 3486, "more": true}
```

`total` is how many rows there are in all, shown above the list. `more`
(or a non-empty `next`) says another page follows; with neither, a page
shorter than the limit is the last. The app asks for the next page when the
last row comes on screen, waits a quarter of a second after the last key
before it searches, and drops the answer to a search nobody is waiting for
any more. A source that takes `{list.search}`, or a `{filter.<field>}`,
does that narrowing itself, and the app does not do it again; a filter
whose options carry a `when` is still the app's, over the rows it has. A
tab with none of this is read whole and searched on your computer, as
before. See [long lists](long-lists.md).

**An action can change one row.** Reading a long list again after every
button is slow. An action's command may answer with the row as it is now,
`{"ok": true, "item": {...}}`: the list replaces the row with the same
`id` in place, and an open detail panel of that row follows. `"removed":
"<id>"` drops a row. Nothing is read again unless the answer also names
sources in `refresh`. See [actions that change one row](change-one-row.md).

**A secret never goes in an argument.** A form's values travel to the
command on its input, as JSON, never on its command line: an argument can
be read by every account on the machine while the command runs.
`{form.<id>}` of a `secret` field in a `run` is refused. The app keeps a
secret only until the command has answered.

**Validation is the command's.** `required` is the one rule the app checks
by itself. For every other rule the command answers `ok: false` with
`errors` by field, and the form draws each message under its field.

### The parts

#### screen

The whole screen.

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `kind` | string | yes | — | views |
| `sources` | mapping | yes | — | the commands the screen reads, by name |
| `tabs` | list | yes | — | one or more tabs; a single tab draws no tab bar |
| `details` | mapping | no | — | detail panels, by name |
| `forms` | mapping | no | — | forms, by name: a sheet of one or more steps |

#### source

A command that prints JSON: a list of items, or one item.

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `run` | string | yes | — | the command and its arguments, as words; no shell reads it. In a package, a command of the package's entrypoint, run where the package is. In one of your own apps, a program on this computer |
| `items` | string | no | — | the key that holds the list when the JSON is an object |
| `every` | string | no | — | read again on this interval while on screen, such as 60s; at least 5s |

#### tab

A list of a source's items, or the fields of one item.

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `id` | string | yes | — | its name |
| `title` | string | yes | — | what the tab says |
| `badge` | mapping | no | — | a count on the tab: {source, when}; the items of the source, or those `when` holds for |
| `view` | string | yes | — | list or detail |
| `source` | string | yes | — | the source it draws |
| `search` | boolean | no | false | list: a field that narrows the rows by their text |
| `filters` | list | no | — | list: {field, title, style, options, default}; a row shows when its field is the chosen value, or when the chosen option's own `when` holds. style is menu or segmented |
| `page_size` | number | no | — | list: the rows of one page, up to 500; the list then asks its source for a page at a time, and for the next when the last row comes on screen. The source's run takes {list.page} and {list.limit}, or {list.cursor}, and names its `items` |
| `group` | string | no | — | list: the field whose value puts a row under a heading |
| `row` | mapping | no | — | list: {title, detail, icon, badges} |
| `open` | string | no | — | list: the detail panel a press on a row opens |
| `empty` | mapping | no | — | {title, detail}: what it says with no item |
| `fields` | list | no | — | detail: {title, value, copy, secret, when} |
| `actions` | mapping | no | — | {primary, row}: the button at the top right, and each row's |

#### badge

A small label on a row; written as text alone it is neutral.

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `text` | string | yes | — | what it says |
| `tones` | mapping | no | — | a tone by what the text is: {open: warn, closed: ok} |
| `when` | string | no | — | drawn only while this holds |

#### detail

A panel for one item: the row it was opened on, or what its own source prints for that row.

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `title` | string | yes | — | the panel's heading |
| `source` | string | no | — | a source read for this row; left out, the row itself |
| `fields` | list | no | — | {title, value, copy, secret, when} |
| `lists` | list | no | — | {title, source, row, empty}: a short list a source prints for this item, such as the replies to a ticket |
| `actions` | list | no | — | the panel's buttons |

#### form

A sheet of steps that ends with a command.

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `title` | string | yes | — | the sheet's heading |
| `steps` | list | no | — | pages, in order; with none, the sheet only confirms and submits |
| `submit` | mapping | yes | — | the action it ends with; it has a run |

#### step

One page of a form: exactly one of pick, fields, fields_from and note.

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `title` | string | no | — | the page's heading |
| `when` | string | no | — | the page is skipped unless this holds |
| `pick` | mapping | no | — | {source, title, detail, search}: choose one item of a source |
| `fields` | list | no | — | the fields, written here |
| `fields_from` | string | no | — | a source that prints {"fields": [...]} with the same keys |
| `note` | string | no | — | text to read before going on |
| `source` | string | no | — | with a note: a source read when the step opens; the note's {step.field} are filled from the one object it prints |

#### field

One field of a form.

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `id` | string | yes | — | its name in the values the command reads |
| `title` | string | yes | — | its label |
| `type` | string | yes | — | text, secret, select, multi-select, toggle, url or textarea |
| `required` | boolean | no | false | the only rule the app checks; every other rule is the command's |
| `default` | string or list | no | — | what it starts as; a multi-select takes a list of the values checked; a secret has none |
| `placeholder` | string | no | — | shown while it is empty |
| `help` | string | no | — | a line under it |
| `options` | list | no | — | select and multi-select: values, or {value, title} |
| `when` | string | no | — | shown only while this holds |

#### action

A button; it does exactly one of run, open, url, copy and refresh.

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `title` | string | yes | — | what the button says |
| `icon` | string | no | — | an SF Symbol name |
| `style` | string | no | plain | plain, primary or destructive; on a row, the first primary action whose `when` holds is drawn as a button on the row, and the rest go in the row's menu |
| `when` | string | no | — | the action is offered only while this holds |
| `confirm` | boolean or mapping | no | — | ask first: true, or {title, detail, destructive} |
| `run` | string | no | — | a command and its arguments; a form's values go to it on its input |
| `await` | mapping | no | — | after run, look again with {run, until, every, timeout} until `until` holds: a sign-in finished in the browser |
| `open` | string | no | — | a form or a detail panel, opened on the row the action is on |
| `url` | string | no | — | an address opened in the browser |
| `copy` | string | no | — | text put on the clipboard |
| `refresh` | boolean or list | no | — | sources read again: true for every one |

#### Text and conditions

{field} is a field of the item at hand: the row, the detail's item, or in a form the item picked, else the row it was opened on. {item.field} is always the row the form was opened on, and {pick.field} what a pick step chose. {form.id} is a field of the form; a source may use it, so a later step can depend on an earlier field. {step.field} is, in a note, a field of what the step's source printed. A dot reaches into an object: {owner.name}. A name that is not there is empty text.

A `when` is one of: `field == value`, `field != value`, `field in [a, b]`. There is nothing else: no and, no or, no arithmetic.

#### What a command reads and prints

A source prints JSON: a list of objects, or an object holding the list under `items`. Every item has an `id`. A detail's source prints one object. A list's source may take what the list is asking for: {list.search} is the text typed, {filter.<field>} the value chosen in that filter (empty for all), {list.page} the page counted from 1, {list.limit} the rows of one page and {list.cursor} the `next` of the answer before. A source that takes {list.search} or a {filter.<field>} does that narrowing itself, and the app does not do it again. Beside its list such a source may print `total`, how many rows there are in all, and `more` (true or false) or `next` (a cursor, empty at the end) to say whether another page follows; with neither, a page shorter than the limit is the last. Write an option and its value as one word, --search={list.search}, so an empty value does not move the next argument into its place.

A command run by an action reads one JSON object on its input:

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `values` | object | yes | — | the form's values by field id: text for most, true or false for a toggle, a list for a multi-select; {} outside a form |
| `item` | object | yes | — | the row the action or the form was opened on, as its source printed it; {} when there is none |
| `pick` | object | no | — | what a form's pick step chose, when it had one |

and prints one JSON object:

| Key | Type | Required | Default | What it is |
| --- | --- | --- | --- | --- |
| `ok` | boolean | yes | — | whether it worked |
| `message` | string | no | — | one line said to the person |
| `errors` | object | no | — | with ok false: a message by field id, drawn under that field |
| `refresh` | list | no | — | sources to read again; left out, the ones on screen |
| `result` | object | no | — | shown once in a panel: {title, note, fields: [{title, value, copy, secret}]} |
| `url` | string | no | — | an address the app opens in the browser |
| `item` | object | no | — | one row as it is now: the list replaces the row with the same id in place, and reads nothing again unless `refresh` names a source |
| `removed` | string | no | — | the id of a row that is gone: the list drops it in place |

A command's whole answer is one line of JSON on its output. What it writes
to its error output is shown only when it printed no JSON, as the reason it
failed. Examples:

```json
{"ok": true, "message": "Saved.", "refresh": ["tickets"]}
{"ok": false, "errors": {"label": "There is already a key called laptop."}}
{"ok": true, "result": {"title": "Your new key", "note": "It is shown once.",
  "fields": [{"title": "Key", "value": "hub_live_…", "copy": true, "secret": true}]}}
{"ok": true, "message": "Finish signing in in your browser.", "url": "https://example.com/signin/mail"}
```

A problem in a views screen is reported at its key, with the line:

```text
apps/tickets.yml:13: screen.tabs[0].serach: unknown key: it takes id, title, badge, view, source, search, filters, page_size, group, row, open, empty, fields, actions
apps/tickets.yml:25: screen.tabs[0].actions.row[1].when: "status = closed" does not read: write it as `field == value`, `field != value` or `field in [a, b]`
acme-hub/apps/hub/app.yml: the screen runs "erase", which is not one of the package's commands: add it to `commands` in package.yml
```

## When a package's app shows

`apps list` lists every app of every package it can reach, in the pinned
release and in your own packages. An app of a package that is not on any
machine or workspace is listed as unavailable, with the command that adds
the package, and the macOS app leaves it off the sidebar. Add the package and
it appears.

Your own apps are always available.

Each app carries the trust of its package, as a widget does: `official`
for the pinned release, `local` for a package you wrote, `third-party`
for one fetched from a git address. Your own apps are `local`.

A CLI from before apps ignores `apps:`. That only keeps the apps out of
its list, so a package with apps needs no `requires.cli`.

## The rules and what each one says

| What is wrong | What it says |
| --- | --- |
| no `format`, or one this CLI does not read | `format is missing: write format: 1`, `format 2 is not one this CLI reads: it reads format 1` |
| `name` is not the file or folder name | `name "talk" does not match where the app lives: it is "chat" there` |
| `name` is not written as a name | `name "My_App": use lower case letters, digits and dashes, starting with a letter, at most 32` |
| no `title`, an empty one, or one too long | `title is missing: it is what the sidebar calls the app`, `title is 52 characters long: at most 40` |
| `icon` is not written as an SF Symbol name | `icon "Not A Symbol" is not an SF Symbol name, such as globe or bubble.left.and.bubble.right` |
| `sidebar` is not a boolean | `sidebar is true or false` |
| `sidebar` and its old name `rail` together | `sidebar is written twice: rail is its old name, so keep only sidebar` |
| `order` out of range | `order is a whole number from 0 to 9999` |
| a key the format does not have | `unknown key "color": an app takes format, name, title, summary, icon, sidebar, order, screen` |
| no `screen`, or no `kind` | `screen is missing: write screen: {kind: web, url: https://example.com}`, `screen.kind is missing: web, board or views` |
| a `kind` this CLI does not know | `screen.kind "native" is not one this CLI knows: web, board or views` |
| a key of another kind | `unknown key "page": a web screen takes kind, url, profile, chrome` |
| `url` missing or not a web address | `screen.url is missing: the address a web screen opens on`, `screen.url "chat.example.com" must start with https:// or http://` |
| `url` with a user or password | `screen.url "…" must not carry a user or a password` |
| `profile` is not a UUID | ``screen.profile "mine" is not a lower case UUID: `devmachine apps add` writes one`` |
| `profile` in a package | `screen.profile is not written in a package: each person's is made from the app's name` |
| `page` is not a page name | `screen.page "home": use lower case letters, digits and dashes, at most 32, and not "home"` |
| a package's default page is too long | `its page would be "…", which is longer than 32: write a shorter screen.page` |
| a board app of yours named `home` with no `page` | ``home would open the page "home" of Home, which is not a page of its own: give it another with screen.page, or `devmachine apps edit home --page <page>` `` |
| a package's `app.yml` is a link | `app.yml must be a real file, not a link or a folder: it has to stay inside its package` |
| a `board.yml` beside a web app | `only a board app ships a board.yml: this screen is web` |
| a shipped board for another surface | `surface "sidebar": a board app is a page of Home, so its board says surface: home` |

## What the commands print

`devmachine apps list --format json` is what the macOS app reads:

```json
{
  "format": 1,
  "packages_release": "v0.20.0",
  "apps": [
    {
      "id": "chat",
      "package": "",
      "app": "chat",
      "title": "Chat",
      "summary": "",
      "icon": "bubble.left.and.bubble.right",
      "sidebar": true,
      "rail": true,
      "order": 10,
      "origin": "config",
      "trust": "local",
      "version": "",
      "path": "/Users/alice/.config/devmachine/apps/chat.yml",
      "screen": {
        "kind": "web",
        "url": "https://chat.example.com",
        "profile": "0b9d6a1e-6f0c-4c58-9d5e-2f1a7c3b4d5e"
      },
      "available": true,
      "unavailable_reason": ""
    }
  ],
  "problems": []
}
```

`id` is the app's name for one of your own and `<package>/<app>` for a
package's. `icon` is `""` for an app that wrote none. `rail` repeats
`sidebar` for a macOS app built before the key was renamed. `origin` is `config`, `release` or `local`. The apps are in
sidebar order. Nothing is left for the reader to work out: a web screen
always has its `profile`, and a board screen has its `page`, the `board`
file behind it and, when the package ships one, the `default_board` the
page starts as.

A problem is `{"path", "line", "message"}`, with `line` left out when the
problem is about the whole file. When the packages cannot be read at all,
because nothing is pinned and the network is down or `packages.lock`
does not read, your own apps are still listed and the reason is one more
problem.

`apps add`, `edit` and `remove` print `{"app", "path"}` or
`{"path", "removed"}`. `apps schema --json` prints the keys and the
screen kinds as data, which is what an agent writing an app reads first.

## The commands

Every `devmachine apps` command works on this computer. Only `apps data`
and `apps run` reach a machine, and only for a package's views screen.

| Command | What it does |
| --- | --- |
| `apps list` | your own apps and those of your packages, in sidebar order, with any problem; `--format json` is what the macOS app reads |
| `apps add <name> (--url <address> \| --board)` | writes `<config>/apps/<name>.yml`: a web app, or a board app |
| `apps edit <name>` | changes only the flags given, on one of your own apps |
| `apps remove <name>` (or `rm`) | deletes one of your own apps; a board's page stays |
| `apps schema [--json]` | prints this format, as text or as data |
| `apps data <app> <source> [--machine m]` | runs one source of a views screen and prints `{"ok": true, "data": ...}` |
| `apps run <app> <action> [--await] [--machine m]` | runs one action of a views screen and prints its answer |

The flags of `add` and `edit`:

| Flag | What it does |
| --- | --- |
| `--url <address>` | a web app, opening on this address |
| `--board` | a board app |
| `--page <page>` | a board app: the page of Home it opens, the app's name when left out |
| `--title <text>` | what the sidebar calls it, the name when left out |
| `--summary <text>` | one line saying what it is for |
| `--icon <symbol>` | an SF Symbol name; `--icon ""` on `edit` goes back to the app's own icon |
| `--sidebar=false` | off the sidebar, in the command palette only |
| `--order <n>` | its place among the apps, lowest first |
| `--chrome=false` | a web app: the page without the browser's bar |

`add`, `edit` and `remove` commit the change when the configuration is a
git repository. Every flag and every output is in [the commands
reference](../reference/commands.md#apps).
