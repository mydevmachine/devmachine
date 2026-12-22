# Devices and the auth file

One configuration can be held by more than one computer: a desk Mac, a
laptop, a tablet, a computer in the office that runs the hub. Each of them is
a *device*. This page explains what a device keeps for itself, why that is
kept out of the configuration, and how the network decides which devices to
trust.

## What a device keeps

Every device has a state directory: `$DEVMACHINE_STATE`, then
`$XDG_STATE_HOME/devmachine`, then `~/.local/state/devmachine`. It holds
three things, and nothing else:

- **Its name**, how it is known in the auth file. Left unset, it is the host
  name before the first dot.
- **Which machine it is.** `devmachine device self <machine>` names the
  machine of the configuration that is this computer; `--none` says it is no
  machine at all.
- **Its key**, an ed25519 key made the first time anything asks for it.

`devmachine device show` prints all three.

## Why `self` moved out of the configuration

`self: true` in `config.yml` says "this machine is the computer I am running
on". With one computer that is true. With two, the configuration is shared,
and the second computer reads the first one's `self: true` as a claim about
itself. Its commands would then run locally what they meant to run on the
other computer.

So the device file wins. When it names a machine, that machine is this
computer and every other `self: true` is somebody else's computer. When it
names none, no machine is this computer. When it says nothing, the
configuration's `self: true` still counts, so nothing changes for a single
computer.

A machine that is this computer by the device file may keep its `hosts`: the
other devices still reach it through them. A machine marked `self: true` in
the file that is *another* device's computer has no address, so a command
aimed at it says so and asks for one.

## The auth file

`auth.yml`, in the configuration directory, lists the devices the hub
answers. Each entry is a name, a role and a public key:

- a **principal** operates the network;
- a **sentinel** answers for the one machine it runs on.

The file holds public keys only, so it is committed with the rest of the
configuration. That makes the repository the authority: whoever can write to
it decides who is trusted. That was already true before the auth file, since
the same person can change every machine's packages.

`devmachine auth join` adds this device as a principal. A new computer joins
by cloning the configuration and running it; `devmachine device join
<repository>` does both in one step, and gives the computer keys of its own
on every workspace, authorized through a hub. Another device can do the same
for it with `devmachine auth add <name> --key <line>`, using what the new
device's `devmachine device show` prints, so no private key ever travels
between computers.

## Who can write to the repository

Every hub follows the configuration's repository and trusts what `auth.yml`
says there within about a minute. It does not check who wrote a commit. So
anything that can push to that repository can make its own key a principal,
and a principal can run commands in every workspace that has a sentinel.

That is wider than it sounds. A workspace logged in to GitHub with your own
account can push to every repository you own, the configuration included,
and so can any process running in it: a coding agent, a dependency's install
script, somebody who got a shell there.

Until trust moves out of git, the rule is that **no workspace holds a
credential that can write to the configuration's repository**:

- Give a workspace a login limited to the repositories it works on: a
  fine-grained token for those repositories only, or a deploy key per
  repository. Never your own account's token or SSH key.
- Or keep the configuration in an account or organization the workspaces'
  logins cannot reach.
- The hub's own git key is a deploy key on the configuration alone, which is
  what it needs.

The fix, moving trust out of git into a signed log the hubs keep, is
in [The trust registry](the-trust-registry.md): in the release since
v0.26.0, hidden and off by default until a later release turns it on.

`devmachine doctor` checks this on the machine it checks. For each
workspace it asks GitHub, as that workspace's account, whether the
workspace's `gh` login or its SSH key could push to the configuration's
repository, and warns under `configuration write` when one could. It pushes
nothing. It only knows how to ask GitHub, so a configuration kept anywhere
else is not checked.

## Signed requests

A device signs each request to the hub with its key. The signature covers
the method, the path with its query, the time, a nonce and a hash of the
body, and travels in four headers: `Devmachine-Key` (the key's SHA256
fingerprint), `Devmachine-Time` (Unix seconds), `Devmachine-Nonce` (random,
new for every request) and `Devmachine-Signature`. The hub refuses a request
whose time is more than five minutes from its own clock, and one whose nonce
it already saw in that window, so a captured request cannot be sent again.
