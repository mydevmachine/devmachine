---
description: "Run a hub, put a sentinel on each machine, and let a second computer join, without changing how anything works until you do."
category: Workspaces
level: Advanced
needs:
  - "The configuration in a Git repository with a remote"
  - "A computer that stays on, inside your tailnet, to run the hub"
  - "At least one machine you set up with devmachine"
related:
  - devmachine-remote.md
  - build-on-devmachine-remote.md
---
# Move your network to a hub

> **Warning: run the hub only on a computer the internet cannot reach.**
> The hub reaches every machine with a sentinel, and runs commands on them.
> It listens on loopback; publish it in your tailnet only, never on a public
> address.

Until now, every computer that drives your machines logs in to each of them
over SSH, and holds its own copy of the configuration. A hub changes that:
one computer of yours answers for the network, each machine keeps one
connection open to it, and any computer you trust can ask it.

Nothing here is required, and each step works without the next. A network
that stops after step 1 behaves exactly as it did before.

[The hub and its sentinels](../how-it-works/hub-and-sentinels.md) explains
the design; this guide is the order to do it in.

## 1. Give each computer its own identity

On every computer that runs the CLI:

```sh
devmachine device name alice-mac
devmachine device show
```

The device's key lives in `~/.local/state/devmachine`, outside the
configuration, and never leaves the computer.

If the configuration marks a machine `self: true`, say which computer it is
on that computer, and on the others say none:

```sh
devmachine device self alice-mac     # on the computer that is that machine
devmachine device self --none        # on every other computer
```

Without a device file, `self: true` keeps working as before. This is what
lets a second computer share the configuration without both claiming to be
the same machine. A machine that is another device's computer needs an
address in its `hosts` for the other devices to reach it.

## 2. Trust the computers you use

On the computer that holds the configuration today:

```sh
devmachine auth join
```

It trusts this device as a principal, in `auth.yml`, and commits it. On any
other computer, after it cloned the configuration, run `devmachine auth join`
there and push, or trust its key from a computer already trusted:

```sh
devmachine auth add bob-laptop --key "ssh-ed25519 AAAA…" --role principal
```

## 3. Start the hub

On the computer that stays on:

```sh
devmachine hub takeover --address http://100.64.0.1:7433
devmachine hub serve --git-sync 1m
```

`takeover` records it in `hub.yml` and pushes; `--git-sync` keeps the
configuration in step with its remote while the hub runs. Run `hub serve` as
a service, the way [Devmachine Remote](devmachine-remote.md) runs
`remote serve`. Check it from any trusted computer:

```sh
devmachine hub get /v1/machines
```

## 4. Put a sentinel on each machine

```sh
devmachine sentinel deploy main --hub http://100.64.0.1:7433
```

It logs in over SSH one last time, installs the sentinel as a service and
trusts its key. From then on the hub answers that machine's sessions and
stats through it: `hub get /v1/machines` shows `"online": true`. A machine
without a sentinel, such as one that is not yours to run a service on, keeps
being reached over SSH.

`sync`, `setup`, and your own `ssh` and `mosh` still log in directly.

## 5. Let the app follow the hub

Nothing to set: once `hub.yml` is in the configuration, the app follows
`devmachine hub events` and shows each machine's sentinel on its Home card.

## Taking it back

- `devmachine sentinel uninstall`, on the machine, removes its service and
  key; `devmachine auth rm main` stops trusting it.
- Stop `hub serve`. Clients go back to SSH by themselves.
- `devmachine device self <machine>` or removing the device file restores
  what `self: true` says.
