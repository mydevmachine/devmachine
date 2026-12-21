# Remote API

> **Warning:** this API reaches your workspaces and can run commands in
> them. Run it only on a machine the internet cannot reach, and at your own
> risk. Read [the warning in the guide](../guides/devmachine-remote.md) before
> you install it.

The HTTP calls `devmachine remote serve` answers. Use it to read your machines,
workspaces and sessions, and to start, type into, read and end a session,
from a program that is not at your computer.

[`remote serve`](commands.md#remote) says how to start it, and
[Devmachine Remote](../how-it-works/devmachine-remote.md) says where to
run it and what protects it.

## Before the first call

- **Address.** `remote serve` listens on `127.0.0.1:7433`. From another device you
  call the address `tailscale serve` publishes, such as
  `https://remote.example.ts.net:7433`. The examples below use
  `$REMOTE` for it.
- **Token.** Every call carries `Authorization: Bearer <token>`, including
  `/v1/health`. Each client has its own, made with
  [`remote token add`](commands.md#remote). The examples use `$TOKEN`.
- **JSON.** Every answer is JSON. A body you send is JSON too, except the
  file in [Send a file](#send-a-file). A field the call does not know is
  refused, so a typo never passes in silence.
- **Size.** A body is at most 1 MiB, and a file at most 100 MiB.

```sh
curl -H "Authorization: Bearer $TOKEN" "$REMOTE/v1/health"
```

```json
{"ok": true, "version": "1.2.3", "capabilities": ["files"]}
```

`capabilities` lists what this server can do beyond the calls every release
answers: `files` ([Send a file](#send-a-file)), `signatures` (devices sign
their requests), `sentinels` and `events` (a hub), `trust` (a hub that keeps
the trust registry). Check for a name before using what it stands for. A
name never changes meaning, and a server that sends no list is an earlier
release: treat every capability as missing.

## For a program in another language

`GET /v1/openapi.json` answers an OpenAPI 3.1 description of every call on
this page. Generate types or a client from it, for example
`npx openapi-typescript openapi.json -o devmachine.d.ts`. The widget and app
formats a client draws are not in it: they have their own contracts,
`/v1/widgets/contract` and `/v1/apps/contract`, each with a `format` number a
client checks against the one it was built for.

## Read

### `GET /v1/machines`

The configured machines. Reads the configuration only; no machine is reached.

```json
{
  "machines": [
    {
      "name": "main",
      "hosts": ["203.0.113.10"],
      "admin_user": "root",
      "port": 22,
      "workspaces": ["alice", "bob"],
      "packages": ["base"],
      "location": "external"
    }
  ]
}
```

### `GET /v1/workspaces`

The configured workspaces. Reads the configuration only.

```json
{
  "workspaces": [
    {"name": "alice", "machine": "main", "user": "alice", "packages": ["dev"], "credentials": {}}
  ]
}
```

### `GET /v1/sessions`

The tmux sessions of every workspace, asked all at once. Add
`?workspace=alice` to ask one, and repeat it to ask several.

```json
{
  "workspaces": [
    {
      "name": "alice",
      "machine": "main",
      "sessions": [
        {
          "name": "checkout-flow",
          "windows": 2,
          "path": "/home/alice/acme-web",
          "branch": "feature/checkout-flow",
          "created_at": "2026-10-08T12:00:00Z",
          "age_seconds": 10800,
          "last_activity_at": "2026-10-08T14:59:58Z",
          "harnesses": ["claude"],
          "busy": true,
          "attention": false
        }
      ]
    },
    {
      "name": "bob",
      "machine": "main",
      "sessions": [],
      "error": {"kind": "unreachable", "message": "machine \"main\": no address answered"}
    }
  ]
}
```

The call answers `200` even when a workspace could not answer: that
workspace carries its own `error`, and the others still answer. The fields
and the kinds of `error` are those of
[`sessions --json`](commands.md#sessions).

### `GET /v1/machines/{machine}/stats`

What one machine is spending. The machine is named in full; there is no
default one. A Remote started with `--gate` answers `501`: stats are read by
the administrative account, which a gated key never reaches.

```json
{
  "mem_total_bytes": 8323072000,
  "mem_used_bytes": 3121152000,
  "mem_available_bytes": 5201920000,
  "swap_total_bytes": 0,
  "swap_used_bytes": 0,
  "disk_total_bytes": 103079215104,
  "disk_used_bytes": 41231686041,
  "disk_available_bytes": 61847529063,
  "load_1": 0.42,
  "load_5": 0.31,
  "load_15": 0.27,
  "cpus": 4
}
```

## Sessions

A session name holds only letters, digits, `_` and `-`, and is matched whole:
`web` never reaches `web-2`.

### `POST /v1/workspaces/{workspace}/sessions`

Starts a detached session.

| Field | Meaning |
| --- | --- |
| `name` | The session's name. Required. |
| `directory` | The folder it starts in. Left out, the account's home. `~` is the workspace's home. |
| `command` | Text typed into the new session and sent, such as `claude`. Left out, the session holds a shell. |

```sh
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"name": "checkout", "directory": "~/dev/acme-web", "command": "claude"}' \
  "$REMOTE/v1/workspaces/alice/sessions"
```

Answers `201`:

```json
{"workspace": "alice", "name": "checkout"}
```

### `POST /v1/workspaces/{workspace}/sessions/{name}/input`

Types text into the session, as if at its keyboard, or presses keys by name.
Send `text` or `keys`, one of the two.

| Field | Meaning |
| --- | --- |
| `text` | What to type. |
| `submit` | Press Return after the text. `true` when left out. |
| `keys` | Keys to press, in order, up to 32: `Enter`, `Escape`, `Tab`, `BTab`, `BSpace`, `Space`, `Up`, `Down`, `Left`, `Right`, `Home`, `End`, `PageUp`, `PageDown`, and `C-` with a letter, such as `C-c`. |

```sh
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"text": "run the tests and fix what fails"}' \
  "$REMOTE/v1/workspaces/alice/sessions/checkout/input"
```

```json
{"ok": true}
```

What you send is typed into whatever the session is running. In a shell it
runs as a command in that workspace.

The text goes in as one paste, so it can be long: the limit is the 1 MiB a
body can be. A program that reads a paste as a paste, as coding agents do,
takes several lines as one message. A program that does not, reads each line
break as Return.

To stop what a session is running, press `C-c`. To leave a coding agent's
menu, press `Escape`:

```sh
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"keys": ["C-c"]}' \
  "$REMOTE/v1/workspaces/alice/sessions/checkout/input"
```

### `GET /v1/workspaces/{workspace}/sessions/{name}/screen`

What the session shows, reaching 300 lines back. `?lines=n` changes how far,
up to 5000.

```json
{"workspace": "alice", "name": "checkout", "screen": "$ make test\nok"}
```

The screen is plain text, without colours.

### `GET /v1/workspaces/{workspace}/sessions/{name}/stream`

Follows the session live, in one request that stays open: server-sent
events, the bytes in each `data` base64.

- `screen`, `{"data", "width", "height"}`: the visible screen with its
  colours, drawn on a cleared terminal with the cursor put back. Feed it to a
  terminal of that size; it always comes first.
- `output`, `{"data"}`: what the session prints, as it prints it, to feed on
  top of the screen.
- `end`, `{"error"}`: the stream stopped, because the session ended (no
  `error`) or something broke.

A new `screen` comes whenever the session shows another pane or its pane
changes size. To resume after a break, follow again: the screen you get
first is where the session is now, so nothing is shown twice or missed. A
stream whose reader falls megabytes behind ends instead of showing old
output late. Comments (`: ping`) keep an idle stream open.

The stream only reads. Type with `input`, as before. Following a session
leaves it detached, so its `alerts` (a bell, an agent waiting) still show.
The hub lists `sessions.stream` on `/v1/health`; a machine reached through
a sentinel that does not list it, or through a gated key, answers
`no-stream`, and the client reads `screen` instead.

### `DELETE /v1/workspaces/{workspace}/sessions/{name}`

Ends the session and every program in it.

```json
{"ok": true}
```

## Run a command

### `POST /v1/workspaces/{workspace}/run`

Runs one command in the workspace, outside any session, and waits for it. Use
it when you need what the command printed and how it ended, which typing into
a session does not give back.

| Field | Meaning |
| --- | --- |
| `command` | What to run. Required. It runs under the account's own login shell, in its home, with nothing on standard input. |
| `timeout_seconds` | How long to wait, up to 600. Left out, 30. |

```sh
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"command": "cd ~/dev/acme-web && git status --short", "timeout_seconds": 60}' \
  "$REMOTE/v1/workspaces/alice/run"
```

```json
{"output": " M README.md\n", "exit_code": 0, "truncated": false}
```

- `output` is what the command wrote to standard output and standard error,
  together, in the order it wrote them.
- `exit_code` is the command's own. A command that fails still answers `200`:
  the call worked, the command did not.
- `truncated` is `true` when the output passed 1 MiB. The rest is dropped,
  the command is stopped, and `exit_code` is then not the command's own.
- When the time runs out the call answers `504`. The command may still be
  running in the workspace.

## Send a file

### `POST /v1/workspaces/{workspace}/files?name={name}`

Saves one file in the workspace and answers the path it landed at. To show a
coding agent an image, send the file, then type the path into its session.

The body is the file itself, as it is, with no form around it. `name` is the
file's name, percent-encoded, and not a path. `Content-Length` is required.

```sh
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/octet-stream" --data-binary @error.png \
  "$REMOTE/v1/workspaces/alice/files?name=error.png"
```

Answers `201`:

```json
{"path": "/home/alice/.cache/devmachine/uploads/error-20261008-143012.png", "bytes": 48213}
```

- The file goes where [`devmachine upload`](commands.md#upload) puts one,
  with the time in its name. A file already there is never replaced.
- Only the workspace's account can read it.
- Nothing deletes it later. Delete it yourself when you are done with it.
- The call has 10 minutes to finish. A file that arrives cut short is not
  kept.
- `Devmachine-Body-SHA256`, the file's SHA-256 in hex, is optional with a
  token. The machine keeps the file only when it matches.
- A [signed request](#the-hub) must send that header, and signs that hash
  in place of the body: the hub checks the signature before the file
  arrives, and the machine checks the file against the hash before keeping
  it.
- On a hub, a machine with a connected sentinel receives the file through
  it, at the pace the file arrives; any other machine receives it over SSH.
  A sentinel older than the hub answers `501` and says to update it.
- A Remote started with `--gate` answers `501`: the gate takes no files.

## What the app draws

These answer what a client needs to draw the app without the configuration
on its own disk. They read the configuration on the computer that serves
them, and change nothing.

| Call | Answers |
| --- | --- |
| `GET /v1/config` | as `config show --format json`: machines, workspaces, defaults, domain, chat |
| `GET /v1/boards` | `{"boards": [{"surface", "page", "board", "problems"}]}`: each board file, the surface's own (no `page`) and each page of it; a surface with no file is left out |
| `GET /v1/widgets` | as `widgets list --format json`: the catalog the boards' `type`s name |
| `GET /v1/widgets/contract` | as `widgets schema --json`: surfaces, views, sizes and providers |
| `GET /v1/apps` | as `apps list --format json` |
| `GET /v1/apps/contract` | as `apps schema --json` |
| `GET /v1/openapi.json` | the OpenAPI 3.1 description of this API |

A client checks `format` in each contract against the one it was built for,
and reads a board's `problems` the way `widgets validate` reports them.

## The hub

`devmachine hub serve` answers every call on this page, and adds:

- **Signed requests.** A device trusted in `auth.yml` signs each request
  with its key instead of sending a token: headers `Devmachine-Key` (the
  key's SHA256 fingerprint), `Devmachine-Time` (Unix seconds, within 5
  minutes of the hub's clock), `Devmachine-Nonce` (16 to 64 characters,
  new for every request: one already seen is refused) and
  `Devmachine-Signature`, over the method, the path with its query, the
  time, the nonce and the SHA-256 of the body. See
  [Devices and the auth file](../how-it-works/devices-and-auth.md).
- **`GET /v1/events`**, a server-sent event stream. It opens with one
  `machine` event per machine that has a sentinel, then sends `machine`
  (`{"name", "online", "last_seen"}`) whenever one goes online or offline,
  and `stats` with each beat a sentinel sends. Lines starting with `:` are
  keep-alives.
- **Machine readings and ports** on `GET /v1/events?machine_stats=1` and
  `?ports=1`, each only when asked. `machine_stats` is
  `{"name", "stats"}`, with `stats` in the shape the `devmachine-app`
  package's `devmachine-stats` prints (`collected_at`, `memory`, `swap`,
  `disk`, `load`, `users`, `ports`, `errors`; no `docker`). The stream opens
  with the latest one of each machine, then sends one whenever a value a
  client shows changes: load to a hundredth, memory, swap and disk to a
  percent, an account's memory to a percent of the machine's, any port. A
  sentinel reads every second and sends at most one a second, so a change
  arrives in about a second; nothing is sent while nothing changes. The
  kernel moves the load average every 5 seconds, so an idle machine still
  sends about one reading every 5 seconds. `port` is `{"name", "port",
  "owner", "change"}`, `change` being `opened` or `closed`; a port whose
  owner changed closes for the old owner, then opens for the new one. The
  ports open now are in the reading: ask for both to start from them. A
  machine that goes offline starts again from its next reading. The
  readings come from the machine's own sentinel, or, when it has none, from
  one of its workspaces' sentinels, which on macOS sees only its own
  account's ports and processes. A machine sends them when its
  `sentinel_capabilities` list `events.stats` and `events.ports`; for any
  other, keep your own timer.
- **Repository events** on `GET /v1/events?git=1`. `git` is `{"name",
  "workspace", "path", "owner", "changed"}`: a repository a session works
  in moved, `changed` listing `head` (a commit, a checkout), `index`
  (staging) and `refs` (a branch, a tag, a fetch). It names the repository
  and nothing else: read what you need from it. The sentinel finds the
  repositories from the folders of the processes inside tmux, every 10
  seconds, and checks them every second, so a commit arrives in about a
  second. `owner` is the account working in it, which `GET /v1/workspaces`
  maps to a workspace; `workspace` is set when a workspace's own sentinel
  saw it, and then `owner` is left out. The machine's sentinel follows a
  repository only into folders its account owns, at most 50 repositories
  an account and 200 a machine. A machine sends them when its `sentinel_capabilities` list
  `events.git`.
- **Recovery key uses** on `GET /v1/events?recovery=1`, from a hub that
  keeps the trust registry. `recovery` is `{"seq", "time", "op", "device"}`:
  an entry signed with the recovery key, sent as the hub takes it. It is
  best effort, like every event: a client too slow to read loses it, so
  `devmachine auth list` and the hub's log stay the record.
- **Session events** on `GET /v1/events?sessions=1`, or
  `?workspace=web&workspace=api` for some workspaces only. A client that
  asks for neither gets the stream above, unchanged. Each `session` event is
  `{"workspace", "machine", "revision", "change", "session"}`, where
  `change` is `created`, `ended` or `changed` (busy, waiting for an answer,
  windows, folder, branch or harness). A session that only ages is not a
  change. Each event has an `id:`. To follow without gaps:
  1. `GET /v1/events/snapshot` (with the same `workspace` filter) reads the
     sessions now and answers `{"event_id", "workspaces": [{"workspace",
     "machine", "revision", "sessions", "error"}]}`.
  2. Open the stream with `Last-Event-ID: <event_id>` (or `?since=`). It
     replays what changed since, then follows.
  3. After a disconnect, reconnect with the last id you saw: a browser's
     EventSource does it by itself.

  `revision` counts one workspace's changes, so a skipped number means an
  event was lost. An id the hub can no longer resume from gets a `reset`
  event and the stream ends: for example, an id from before the hub
  restarted, or older than its last 512 session events. A client too slow
  to keep up gets the same. Go back to step 1. The hub reads sessions every
  3 seconds while a client follows them, through machines with a sentinel
  online. A machine reached over SSH is read only for the snapshot.
  When a machine's sentinel goes offline, the snapshot keeps that
  workspace's last sessions with an `error`. A workspace taken out of the
  configuration ends its sessions.
- **Sentinel fields** on `GET /v1/machines`: `sentinel` (one is trusted
  for it), `online`, `last_seen`, `sentinel_version` and
  `sentinel_capabilities`: what the sentinel can do beyond what every
  sentinel does (`run.input`, `files.save`), absent when it predates the
  list; `sentinels`: the names of the machine's sentinels connected to this
  hub, `<machine>.<workspace>` for a workspace's own.
- **`/v1/sentinel/*`**, the sentinels' own channel, which answers no other
  key and no token.

## The private layer

A hub that lists `private` on `/v1/health` holds the private layer of a
[split configuration](../how-it-works/versioning-your-configuration.md#with-a-hub)
on `/v1/private`. Only a principal's signed request opens it, and another
hub's to read: a token never does.

- `GET` answers the layer held, or `404` with the kind `no-private-layer`.
- `POST` takes a new version, signed by a principal and made from the one
  held, and answers `201` with its `version`. A version not made from the one
  held gets `409`, and the caller reads it again and joins the two.

A hub that also lists `private.settings` reads a private layer that holds
package settings (`private.yml` format 2), and one that lists `private.hubs`
finds the other hubs' addresses there (`hub.yml` format 2).

## Delegates

On a hub that lists `delegates` on `/v1/health`, a
[delegate](../how-it-works/delegates.md) signs its requests with its
workspace's key. It opens `health`, `openapi.json`, and the workspace and
session calls on this page, for the workspaces it was given and at its level;
everything else answers `403`. `GET /v1/workspaces` lists those workspaces
only, each with `name`, `machine` and `can`.

## Pairing

A hub run with pairing on lists `pairing` on `/v1/health`. Pairing is off by
default until it has been reviewed. These are the calls an app makes to join
with a link a principal's `devmachine pair new` printed
(`devmachine://pair?hub=…&key=SHA256:…&t=…&c=…`). `c` is a secret for
the code both screens show. It never goes to the hub, so neither the hub nor
anyone on the way can make a key of their own that shows the same code:

- `POST /v1/pair/requests`, unsigned, with `{"ticket", "key", "name"?,
  "device_name"?}`. The answer's `role` is `principal`, or `sentinel` for
  a machine's ticket (the link then carries `as=machine`). The ticket's name wins over `name`, and `name` over
  `device_name`. A name or key already trusted answers `409 taken` and
  leaves the ticket unspent, without saying which. `key` is the new device's public key, as one
  authorized_keys line. It answers `201` with `{"id", "name", "role",
  "fingerprint", "expires", "hub_key", "signature"}`, or `403 no-ticket`.
  Check that `hub_key`'s fingerprint is the link's `key`, then check
  `signature` (an SSH signature, base64) with it over
  `devmachine-pair-v1\n<id>\n<fingerprint>\n<hash>\n<role>\n<name>`, where `<hash>` is the
  hex SHA-256 of `devmachine-pair-ticket\n<ticket>`. Then show the code:
  take the SHA-256 of `devmachine-pair-code-v2\n<c>\n<key>\n<role>\n<name>`,
  with the key as one line without a comment and `role` and `name` from the
  answer; read bytes 0–3 and 4–7 as big-endian
  integers, and print each modulo 1000 as three digits, a space between.
- `GET /v1/pair/requests/{id}/state`, signed with the new key (the usual
  signature headers), answers `{"state"}`: `pending`, `approved`, `denied`
  or `expired`, and `signature`, the hub key's signature over
  `devmachine-pair-state-v1\n<id>\n<state>`: act on no state it does not
  sign. Once `approved`, the device is in when its signed calls stop
  answering `401`.

A principal's own key opens `POST /v1/pair/tickets`, `GET
/v1/pair/requests`, `POST /v1/pair/requests/{id}/approve|deny`, `POST
/v1/pair/revoke` and `GET /v1/pair/devices`; `devmachine pair` wraps them.
A waiting request carries `ticket`, the ticket's hash, so the principal
that made it finds the link's secret it kept and works out the code itself;
the hub never has it. Approving does not trust anybody: once the hub has the
approval, the principal writes the trust, as `auth add` does. A revoked key is refused at once and its open streams end.

## Errors

A call that fails answers its status and one object:

```json
{"error": {"kind": "session-not-found", "message": "no session with that name"}}
```

| Status | `kind` | Meaning |
| --- | --- | --- |
| 400 | `bad-request` | The body is not the JSON the call reads, `lines` is not a number above zero, `directory` holds a line break, `name` is not a file name, or a file arrived cut short. |
| 400 | `bad-name` | The session name holds a character that is not allowed. |
| 400 | `bad-key` | A key in `keys` is not one that can be pressed. |
| 401 | `unauthorized` | No token, or the wrong one. |
| 403 | `forbidden` | The caller's tailnet login is not one `--allow-login` names. |
| 404 | `not-configured` | No machine or workspace of that name in the configuration. |
| 404 | `session-not-found` | The workspace has no session of that name. |
| 409 | `session-exists` | The name is already a session. |
| 411 | `bad-request` | A file was sent without `Content-Length`. |
| 413 | `too-large` | The file is over 100 MiB. |
| 501 | `unavailable` | The call is left out by how `remote serve` was started, such as stats behind `--gate`, or the workspace's gate is too old to take a file. |
| 501 | `no-stream` | The machine is reached in a way that cannot follow a session: read its `screen` instead. |
| 502 | `machine-error` | The machine could not be reached, or refused the login. `message` says which. |
| 503 | `no-configuration` | The server has no configuration it can read yet. |
| 503 | `unavailable` | The server cannot read its token file. |
| 504 | `timeout` | The machine did not answer in time: 30 seconds, 10 minutes for a file, or what `run` was given. |

Branch on `kind`. `message` is for a person to read and can change.

## What it does not do

There is no call for `sync`, `expose`, `dns` or `credentials`, and nothing
runs as the administrative account. Those change how a machine is set up, and
stay on the computer that holds your keychain.
