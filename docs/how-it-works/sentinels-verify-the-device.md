# Sentinels verify the device (design)

> **Status: design under security review, with [the trust
> registry](the-trust-registry.md). Nothing on this page is in a release.**
> The code ships off by default and stays off until the review has happened.

Today a sentinel runs what its hub signs. The hub's key is the authority for
every machine, so taking over a hub is taking over the network. This page
describes how the sentinel stops trusting the hub for anything that changes
a machine, so that a hub becomes a relay: it can drop or delay a request, and
it cannot create one.

## What the hub sends today

A hub reaches a machine's sentinel with one operation for almost
everything: `run`, a shell command and the account to run it as, built by
the hub. Session commands, `run`, and a file sent to a workspace are all
shell commands the hub writes. The sentinel checks that the hub signed the
request, and runs it.

A sentinel that checks a device's signature cannot check a shell command
against it: the device signed an API request (`POST
/v1/workspaces/alice/sessions/build/input`, with a body), not the command
the hub made of it. So the sentinel has to make the command itself, from
the request the device signed.

## The design

### Typed operations with the device's signature

For each request that changes a machine, the hub sends a typed operation
in place of `run`, and attaches the **origin**: what the device signed.

| API request | Operation |
|---|---|
| `POST /v1/workspaces/{w}/sessions` | `sessions.create` |
| `POST /v1/workspaces/{w}/sessions/{s}/input` | `sessions.send` or `sessions.keys` |
| `DELETE /v1/workspaces/{w}/sessions/{s}` | `sessions.kill` |
| `POST /v1/workspaces/{w}/run` | `exec` |
| `POST /v1/workspaces/{w}/files` | `files.save` |

The origin is the request's method, its path and query, its body (or, for
a file, the body's SHA-256), and the device's four signature headers. The
sentinel:

1. verifies the signature over method, path, time, nonce and body hash,
   exactly as a hub does;
2. finds the key in its own verified copy of the trust registry, and
   requires a principal;
3. refuses a nonce it already saw within the time window;
4. reads the operation and its arguments **from the origin**, not from what
   the hub put beside it, and refuses the request when the two differ;
5. maps the workspace in the path to its account with a list pinned at
   `sentinel deploy`, never with the account the hub names;
6. for a file, checks the file it receives against the hash the device
   signed, before keeping it.

### Reads stay with the hub, by name

Listing sessions, reading a session's screen, the machine's stats and the
lock are reads. They stay authorized by the hub, to keep them cheap, but as
the typed operations `sessions.list`, `sessions.screen`, `sessions.stream`, `stats` and
`lock.*`, whose commands the sentinel writes itself. A hub cannot turn a
read into a write.

A session's screen is the exception once the cut-over below has passed: it
can hold secrets, and `sessions.stream` follows it live, so from then on
`sessions.screen` and `sessions.stream` need the asking device's signature
as a change does. The hub passes the device's `GET` beside them; the sentinel
checks it the same way, refuses a signature it already took (remembered in
memory only, since a read changes nothing and a screen is polled often), and leaves out
only the stream's output id, which names where the hub receives the frames.
A client with a bearer token can still list sessions after the cut-over, but
no longer read a screen.

| Operation | Authorized by |
|---|---|
| `sessions.list` | the hub, as the workspace's pinned account |
| `sessions.screen`, `sessions.stream` | the hub, as the workspace's pinned account, until the cut-over; the device after it |
| `stats`, `lock.take`, `lock.release`, `lock.show` | the hub |
| `sessions.create`, `sessions.send`, `sessions.keys`, `sessions.kill`, `exec`, `files.save` | the device, checked by the sentinel |
| `run`, `run.input` | the hub, until the cut-over below; refused after it |

### The registry on the sentinel

`sentinel deploy`, from a device that pinned the registry's anchor, gives
the sentinel the anchor and the list of workspace accounts on its machine.
The sentinel reads the log from its hub (`GET /v1/trust`, signed with its own
key, which the registry trusts as a sentinel), verifies it from the anchor,
and keeps it in its state directory. It refreshes every minute, sooner while
its copy does not verify yet (two seconds, doubling up to the minute: right
after a deploy it lacks the head the deploy pinned), and when it
meets a key it does not know. Like a device, it never adopts a log that
drops history it already verified.

### The cut-over

A sentinel from an earlier release keeps accepting hub-signed `run`. A new
sentinel accepts it until a date the owner sets at `sentinel deploy`, and
refuses it after that date; with no date, it keeps accepting it, which is
today's behavior. Before the date, the hub already sends typed operations
with an origin whenever the request was signed by a device and the sentinel
says, in its heartbeat, that it verifies origins. So the owner can watch the
network work on the new path before closing the old one.

### Scoped clients

A phone, a script or an agent will get a key of its own with a scope (which
workspaces, which operations), checked by the sentinel the same way, in
place of a bearer token the hub vouches for. Bearer tokens stay accepted for
reading, a session's screen aside once the cut-over has passed; writing with
one continues only where the owner turns it on. The
scope format comes with capabilities and is not part of the first step.

## What is built

Everything is behind hidden flags, off unless the device that runs
`sentinel deploy` pinned a registry anchor:

- `sentinel run --trust-anchor <anchor> --account <workspace>=<account>
  [--hub-commands-until <time>]` turns the check on. The sentinel keeps its
  registry copy in its state directory, reads it from every hub each minute,
  and says `verifies` in its heartbeat once the copy holds a log.
- `sentinel deploy` adds those flags from the device's pinned anchor and the
  machine's workspaces. `--hub-commands-until` (hidden) sets the cut-over.
  Without it, deploy and the sentinel both warn that the hub's own commands
  still run, as any account.
- The sentinel notes each change it runs in its state directory before
  running it, and keeps it ten minutes (twice the signature's allowed skew),
  so a restart cannot let a hub send one it already relayed. While that file
  cannot be read or written, it runs no change.
- The hub sends typed operations, with the device's request as `origin`, to
  a sentinel that says it verifies: changes, the session list and screen,
  and stats. Every other sentinel gets what it got before.
- A refused request reaches the device as `403 forbidden`.

Scoped clients are not built yet.

## What it guarantees

- A hub changed to send its own commands gets every write refused by the
  sentinels once the cut-over date has passed, and every read of a session's
  screen too.
- Only for a machine the hub cannot reach over SSH: a hub falls back to SSH
  for a machine whose sentinel is not connected, and a sentinel cannot refuse
  what never goes through it. A hub's clone of the configuration holds no SSH
  key (`keys/` is not in git); do not give the hub's account one for a
  machine with a sentinel.
- With the trust registry, a hub can no longer admit a device either. A hub
  on a server with a public address becomes acceptable, and the docs will
  say so once both are released.

## For the reviewer

1. Reads other than a session's screen stay hub-authorized: the session list
   names sessions and the stats show load, neither shows what a terminal
   holds.
2. The workspace-to-account list is pinned at deploy. A new workspace needs
   `sentinel deploy` again, until per-workspace sentinels make the list
   unnecessary.
3. The cut-over date is set per sentinel. Is a network-wide switch better?
   Until that date the hub can still run its own commands, as any account:
   the check protects nothing before it. Every hub must run a release that
   sends typed operations before the date, or its changes stop working.
4. A hub that withholds a newer revocation keeps the revoked device trusted
   on the sentinels it serves until another hub delivers it. Should a
   sentinel stop running changes once its copy is older than some age?
