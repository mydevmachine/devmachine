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
reading and ending a session, `run`, and stats. The sentinel runs them on
its machine, each workspace's under that workspace's own account (it runs as
root and switches with `sudo`), and sends back the output. Because the
commands are the same, the answers are the same.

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

## One hub at a time

Several devices may be able to run the hub, but only one should at a time.
`hub takeover` records the hub in `hub.yml` in the configuration and pushes
it; two devices taking over at once both commit, only one push is a
fast-forward, and the other takes its commit back and says who won. The
configuration's remote is the referee, so no device needs to reach another
to decide. `hub.yml` also records the new hub's public key. Sentinels keep
the address and the key they were deployed with: after a takeover, deploy
them again, or they refuse the new hub's requests.

`hub serve --git-sync` keeps the configuration's repository in step with its
remote, so a device that takes over later starts from what the last hub saw.
