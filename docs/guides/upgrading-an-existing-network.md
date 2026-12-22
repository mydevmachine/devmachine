---
description: "A new release is out and your network has hubs and sentinels. One command brings each of them to the new version, hubs first, and proves each one answers before it moves on."
category: Get started
level: Beginner
needs:
  - "A network with a hub and sentinels (see Move your network to a hub)"
  - "This computer trusted by the hub (`devmachine auth join`)"
related:
  - move-to-a-hub.md
  - ../upgrade.md
  - ../how-it-works/updating.md
---
# Upgrading an existing network

A hub and its sentinels are copies of the CLI installed on your machines.
They keep the version they were installed with, so after you upgrade the CLI
they run the earlier one. That works: each side serves the other the way it
did. A feature that needs the new version on a machine waits until the
machine has it.

`devmachine update` brings them along. You do nothing by hand.

## See the plan first

```
devmachine update --check
```

It runs doctor, the sync check and the network plan, and changes nothing:

```
==> 3/3 Network
  main (hub and sentinel): upgrade 0.24.0 → 0.25.0
  office (sentinel): upgrade 0.24.0 → 0.25.0
  laptop-vm: no sentinel or hub
```

`--format json` gives the same plan to a program, one entry per machine with
its `plan`, `from`, `to`, `hub` and `sentinel`.

## Upgrade

```
devmachine update
```

After the CLI, the packages pin, the skills, doctor and the sync check, it
shows the same plan and asks one question:

```
Apply these changes with sync, and upgrade the network? [y/N]: y

==> upgrade main
  main (hub and sentinel): upgraded 0.24.0 → 0.25.0

==> upgrade office
  office (sentinel): upgraded 0.24.0 → 0.25.0
```

On each machine the new binary goes in next to the old one. The hub restarts
and must answer as the new version, then the sentinel restarts and must come
back online through a hub and list each workspace's sessions. Machines with
a hub go first, because a new hub still serves the sentinels that have not
moved yet.

Your sessions keep running. They live in tmux, under each workspace's
account, and nothing here ends them.

## When a machine is offline

It is skipped and named in the summary. The rest of the network works in the
mixed state, and the next `devmachine update` picks it up. Running `update`
again is always safe: a machine already at the new version is `current`.

## When something goes wrong

If a hub or a sentinel does not answer within 90 seconds of its restart, the
previous version goes back on that machine and the summary says why:

```
  office (sentinel): kept the previous version: the sentinel on office did not answer as 0.25.0: it is not online yet
```

To go back later, on a machine where the new version misbehaves:

```
devmachine update --rollback office
```

It puts back the version the machine ran before its last upgrade, restarts
the hub and sentinel on it, and checks they answer.

## What a new version lets you do afterwards

An upgrade changes nothing about how the network works; these wait until you
ask for them:

- **v0.27 and v0.28:** `devmachine config split` takes addresses, logins,
  routes, the domain, the hubs' addresses and private package settings out
  of Git, onto the hubs. The hubs' addresses and private settings move only
  once every hub runs v0.28. See [Move your network to a
  hub](move-to-a-hub.md#6-keep-addresses-out-of-git-optional).
- **v0.27:** `devmachine workspaces delegate` lets one workspace work in
  others through the hub.
- **v0.29:** `devmachine device join <repository>` brings a new computer in
  with one command ([A new or replaced computer](a-new-or-replaced-computer.md)),
  and `machines add --access account` adds a server where you have only an
  account.

## Not covered

- A machine reached only over SSH, with no sentinel, is left as it is. It
  keeps working the way it did.
- `doctor` says when a machine's hub or sentinel runs an older version, with
  the command that upgrades it. It is a warning, never a failure.
