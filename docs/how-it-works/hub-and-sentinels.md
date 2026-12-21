# The hub and its sentinels

Before the hub, every question about a machine was a new SSH login: the
app's session list, its stats, a widget. With one computer that is slow;
with two, every login happens twice, and a server's fail2ban sees a crowd.
This page explains how the hub and the sentinels change that, and what they
deliberately leave alone.

## The roles

- The **hub** is `devmachine hub serve`: the same API as `remote serve`,
  plus a channel for sentinels and a stream of events. It runs on one
  computer of your choice, ideally one that stays on.
- A **sentinel** is `devmachine sentinel run`, a service on a machine. It
  answers the hub for that machine.
- A **client** is anything that calls the hub: the app, a phone, the CLI
  (`hub get`), a script.

All three are the same `devmachine` binary.

## Why the sentinel dials the hub

A sentinel opens no port. It makes one request to the hub,
`GET /v1/sentinel/stream`, and keeps it open; the hub writes each request
it has for that machine down that stream, one line each, and the sentinel
posts each answer back. So:

- a machine behind NAT, such as one in an office, works without any port
  forwarded;
- no firewall rule is added on the machine;
- nothing on the machine listens for anybody to attack.

The hub itself still listens on loopback only, like `remote serve`, and is
published in your tailnet with `tailscale serve`.

## What goes through a sentinel, and what does not

When a machine's sentinel is connected, the hub sends it the commands it
would otherwise have run over SSH: the session list, starting, typing into,
reading and ending a session, `run`, a file sent to a workspace, and stats. The sentinel runs them on
its machine, each workspace's under that workspace's own account (it runs as
root and switches with `sudo`), and sends back the output. Because the
commands are the same, the answers are the same.

A request carries its command's input in itself only when the input is
short text. A file, or any longer or binary input, stays on the hub: the
request names it, and the sentinel reads it with one more call to the hub,
`GET /v1/sentinel/input/{id}`, which only that machine's sentinel can make,
once. A file sent to the hub thus reaches the machine as it arrives, without
being held whole in memory or on the hub's disk.

These still use SSH, on purpose:

- `setup` and the first login, because the sentinel is installed after them;
- `sync`, for now;
- your own terminal: `ssh` and `mosh` into a workspace never go through the
  hub;
- any machine without a sentinel, including machines that are not yours to
  run a service on.

A request for a machine whose sentinel is not connected simply takes the
SSH path. A request that was already on its way when the sentinel dropped
fails, rather than being sent again over SSH, because the first attempt may
already have done its work.

## Knowing a machine is online

A sentinel posts a beat every 20 seconds, carrying the machine's stats. The
machine counts as online while its stream is open and its last beat is
recent; after 60 seconds of silence, or as soon as the stream closes, it is
offline. Each change is an event on `/v1/events`, so a client learns it
without asking. The hub does not probe machines without a sentinel.

## Who may call

The hub answers two kinds of caller:

- a client with a token from `--token-file`, as `remote serve` always did;
- a device whose key is in `auth.yml`, which signs each request (see
  [Devices and the auth file](devices-and-auth.md)).

A sentinel's key opens the sentinel channel and nothing else, and the
channel opens to nothing but a sentinel's key. A sentinel answers only for
the machine it is trusted under: the hub takes the machine's name from the
key, never from anything the sentinel sends.

Every signed request carries a nonce, and the hub answers each nonce once:
a request somebody captured cannot be sent again.

The other direction is signed too. The sentinel runs as root, so it must
never run what its hub did not send. The hub signs every request it puts on
a stream with its own device key, together with the machine it is meant for
and the time it was sent; the sentinel holds the hub's public key, given at
install (`--hub-key`, taken from `hub.yml` by `sentinel deploy`), and refuses
a request another key signed, one meant for another machine, one more than
5 minutes old, or one it already ran. So a sentinel pointed at the wrong
address, or reached by somebody in between, runs nothing.

## Several hubs

A network may run more than one hub, and each answers for all of it.
`hub.yml`, in the configuration, lists them: each hub's name, the address
sentinels and clients reach it at, and its public key. In a split
configuration the addresses are in the private layer instead, and `hub.yml`
keeps the names and keys. Every sentinel keeps a
connection open to every hub it was deployed with, so each hub sees every
machine, and a client asks the first hub that answers. When one hub's
computer is off, the others keep answering, and nothing has to fail over.

Requests from two hubs to the same machine take turns on the sentinel's lock.

`hub join` and `hub leave` change `hub.yml` and push it. When two devices
change it at once, the push that is not a fast-forward is refused; that
device pulls, applies its change again and pushes. The configuration's
remote is the referee, so no device needs to reach another.

`hub deploy` runs a hub on any machine of the configuration: it clones the
configuration there with a git key of its own, and `hub serve --git-sync`
keeps that clone in step with the remote, so a new trusted device or
sentinel reaches every hub within a minute. Sentinels keep the hubs and keys
they were deployed with: after a hub joins or leaves, run `sentinel deploy`
again for each machine.

A hub reaches a machine that has no sentinel over SSH, with the keys of the
computer it runs on. A deployed hub has none of yours, so give every machine
you want reached through it a sentinel.

## A sentinel per workspace

The machine's sentinel runs as root, so whoever controls it controls every
account on the machine. A workspace can have a sentinel of its own instead,
which runs as the workspace's account and nothing else:

```
devmachine sentinel deploy main --workspace web
```

It is trusted as `main.web`, with the machine and the workspace in its
entry, and installed as a system service that runs as the account: a
systemd unit with `User=` on Linux, a LaunchDaemon with `UserName` on
macOS. A user service or a LaunchAgent would wait for the account to log
in, which the account of a server's workspace never does. Its key lives in
the account's `~/.devmachine-sentinel`.

The hub sends a workspace's requests to that workspace's sentinel when it
is connected, and everything else (other workspaces, stats, the lock) to
the machine's sentinel. Each request goes to one sentinel, and only that
sentinel may answer it or read the input it carries. A workspace sentinel
refuses a request for any other account; it has no root to give one.

A workspace's sentinel answers for its workspace and nothing else: it
refuses a request for another workspace or for the machine, whatever the
hub sends it. The machine's figures come from the machine's sentinel only.

The machine's sentinel stays until you retire it. To move a whole machine
off root:

```
devmachine sentinel deploy main --every-workspace --retire-root
```

It deploys a sentinel for each workspace on the machine, checks that each
one's service is running, and only then removes the machine's sentinel and
takes it out of trust. If one is not running, the machine's sentinel stays.

With only workspace sentinels left, the machine still counts as online and
its stats come from the workspaces' sentinels, read as their accounts see
the machine; a workspace's sentinel could lie about them, and about nothing
else. A workspace without a sentinel of its own is reached over SSH again,
as on a machine with no sentinel. A workspace whose account is root cannot
have one: it would be the machine's. To remove a workspace's sentinel, run `sentinel uninstall
--workspace web` on the machine and `auth rm main.web`.

A machine named like a workspace sentinel (`main.web`) would clash with it,
and `sentinel deploy` refuses. An older CLI that rewrites `auth.yml` drops
the sentinel's machine and workspace; the sentinel then answers for a
machine called `main.web`, which does not exist, so it loses access instead
of gaining any. A hub from before this release does the same, and the
sentinel refuses what it sends for `main.web`: upgrade the hubs before you
deploy a workspace's sentinel.
