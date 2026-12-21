---
description: "Add a laptop, a tablet or a server to your network with a single-use link: both screens show the same code, you approve on the device that made the link, and one command cuts a device off everywhere."
category: Security
level: Intermediate
needs:
  - "devmachine v0.26.0 or later on every device"
  - "A hub you can restart with pairing on"
related:
  - log-in-with-1password.md
  - move-to-a-hub.md
---
# Pair a device

> **In v0.26.0, hidden and off by default.** Pairing works and a VM scenario
> proves it end to end, but a hub only accepts tickets when it is started
> with pairing on. Until a later release turns it on, `auth join` and
> `auth add --key` stay the way to add a device.

Pairing adds a device to your network without copying a key by hand. One
device you already trust makes a link, the new device opens it, both screens
show the same six-digit code, and you approve. Nothing secret crosses the
hub: the hub only relays a public key and a ticket.

The example below adds a laptop, `laptop`, to a network whose hub is
`hub.example.com`, from a desk Mac that is already a principal.

## Turn pairing on

The hub needs the hidden `--pairing` flag on its `hub serve` command line.
`hub deploy` does not add it in v0.26.0, so add it to the hub's service and
restart it. The hub says so in its log:

```
Pairing new devices with a ticket: on.
```

and lists `pairing` on `/v1/health`. Turn it off again by removing the flag;
devices already paired stay trusted.

## 1. Make a link on a trusted device

On the desk Mac:

```
devmachine pair new --name laptop
```

It prints a `devmachine://pair?…` link and the same link as a QR code. The
link holds four things: the hub's address, its key's fingerprint, a ticket,
and a secret. The **ticket** is what the hub knows about: it keeps only its
hash, for 15 minutes by default (`--ttl`, a day at most), and it works once.
The **secret** never goes to the hub. It stays in the link and on the desk
Mac, and the code both screens show is made from it, so a hub that wanted to
slip its own key in cannot produce the right code.

A new `pair new` replaces your previous unused ticket. `--name` fixes the
name the device is trusted under; without it, the new device's own `--name`
counts, else its computer's name.

## 2. Join from the new device

Send the link to the laptop any way you like (scan the QR code, paste it), and
run:

```
devmachine pair join 'devmachine://pair?hub=…'
```

`join` makes the laptop's key if it has none and sends only the **public**
key, with the ticket. It checks that the hub's answer is signed by the hub key
the link names, so a look-alike address cannot answer for your hub. Then it
prints a code and waits:

```
Asked https://hub.example.com to trust this device as laptop.

  Code: 482 913

Check that the principal sees the same code, then wait here.
```

## 3. Approve on the device that made the link

Back on the desk Mac, list who is waiting:

```
devmachine pair pending
```

Each request shows its name, role and key fingerprint, never the code: the
new device's screen is the only place the code comes from. Read it off the
laptop and approve:

```
devmachine pair approve <id> --code "482 913"
```

The desk Mac works the code out itself, from the secret it kept and the key
the request carries, and compares. A wrong code is refused without saying the
right one. A request whose role or name is not the ticket's is refused too.
Only the device that ran `pair new` can approve, because only it holds the
secret.

It answers `Approved laptop as a principal. It is in once the hub has the
change.` The key is trusted the same way `auth add` trusts one: an
entry in [the trust registry](../how-it-works/the-trust-registry.md) when it
is on, otherwise `auth.yml`, committed and pushed. The laptop's `pair join`
returns, and the laptop can use the hub.

`pair deny <id>` refuses a waiting device instead.

## Enroll a machine with one line

A server can join the same way, with no SSH from you:

```
devmachine pair new --machine build
```

prints one line to run on the machine. It installs devmachine, then runs
`pair join` with sudo. That join sends the sentinel's own key first, because
the link sits in the command's arguments where other accounts on the machine
could read it. It then says what the machine accepts (anyone the hub trusts as
a principal can run commands on it as root) and asks before it shows the
code, unless `--yes`.

You approve with the code as above. The machine then installs its sentinel as
a root service for that hub, the same one `sentinel install` writes, and the
key is trusted as that machine's sentinel. It never replaces a sentinel
already trusted under that name. The machine must reach the hub; `setup` and
`sync` still go over SSH. `sudo devmachine sentinel uninstall` on the machine
takes the sentinel off again.

## Cut a device off

```
devmachine pair revoke laptop
```

prints `laptop is no longer trusted, and <hubs> refused it at once.` It
removes the device's trust and has **every** hub refuse its key at once and
end what it has open, before the change itself reaches them. A hub keeps
refusing it while it runs with pairing on, until the key is trusted again. A
sentinel that checks signatures stops trusting the key when the change
reaches it.

`pair devices` lists the trusted devices with when the hub last saw each.

## What it protects against

- **A hub that wants in.** The hub never sees the secret, so it cannot compute
  the code for a key of its own. Its answers are checked against the key
  fingerprint in the link.
- **A leaked link.** The ticket works once and expires. Someone who opens it
  first gets a code on *their* screen that you never read off your new device,
  and you deny the request.
- **A stolen ticket on the server.** The hub keeps only the ticket's hash.

Pairing does not replace comparing codes: approve only the code you read off
the device in front of you.

## How it is tested

The `network-trust` acceptance scenario runs all of this on one disposable
VM: a machine enrolls with `pair new --machine` and `pair join --yes`, a
wrong code is refused, a second device pairs from its own state directory and
is revoked, then the trust registry takes over. See
[Development](../development.md). The wire format is in [the Remote
API](../reference/remote-api.md#pairing), and every flag in
[`pair`](../reference/commands.md#pair).
