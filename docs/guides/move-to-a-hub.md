---
description: "Run a hub, put a sentinel on each machine, keep addresses out of Git, let workspaces work in each other, and bring in a new computer with one command, without changing how anything works until you do."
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

Once a hub runs (step 3), a computer that comes later needs none of this by
hand: `devmachine device join <repository>` clones the configuration, names
the device, asks to be trusted and gives it keys of its own on every
workspace. See [A new or replaced computer](a-new-or-replaced-computer.md).

## 3. Run the hubs

Pick one or two machines that stay on, inside your tailnet. Two is better:
when one is off, the other answers.

```sh
devmachine hub deploy main
devmachine hub deploy office
devmachine hub status
```

Each `deploy` installs the CLI on the machine, runs `hub serve` there as a
service under its admin login, puts it on the machine's tailnet address with
`tailscale serve`, and records it in `hub.yml`. The hub clones your
configuration with a git key of its own; with the `gh` CLI logged in, that
key is added to the repository as a deploy key for you. Without it, `deploy`
prints the key: add it to the repository with write access and run `deploy`
again.

A computer of yours that stays on can be a hub too: run `hub serve --git-sync
1m` there as a service, publish it with `tailscale serve`, then
`devmachine hub join --address http://100.64.0.1:7433`.

Check from any trusted computer:

```sh
devmachine hub get /v1/machines
```

## 4. Put a sentinel on each machine

```sh
devmachine sentinel deploy main
```

It logs in over SSH one last time, installs the sentinel as a service and
trusts its key. The sentinel connects to every hub in `hub.yml`. From then on
the hubs answer that machine's sessions and stats through it: `hub get
/v1/machines` shows `"online": true`. A machine without a sentinel, such as
one that is not yours to run a service on or one outside your tailnet, keeps
being reached over SSH from your computer.

After a hub joins or leaves, run `sentinel deploy` again for each machine.

`sync`, `setup`, and your own `ssh` and `mosh` still log in directly.

## 5. Let the app follow the hub

Nothing to set: once `hub.yml` is in the configuration, the app follows
`devmachine hub events` and shows each machine's sentinel on its Home card.

The app can do steps 2 to 4 for you: Settings → Hub explains the hub, trusts
this Mac, runs a hub on the machines you pick and installs the sentinels,
showing each command's output. A network with no hub sees the offer once, at
the bottom of Home.

## 6. Keep addresses out of Git (optional)

With two hubs running, the addresses, logins, which machine each workspace
lives on, the published routes and the domain can leave the repository:

```sh
devmachine config split          # what would move, and changes nothing
devmachine config split --yes
```

They move to `private.yml`, which Git ignores and the hubs hold, signed by
the computer that wrote it. Since v0.28 the hubs' own addresses and every
package setting marked `private: true` move too, once every hub runs v0.28
or later. Everything works as before; the hubs wait for the `config.yml`
that goes with the new layer before they use it.

From then on a change made with the CLI reaches the hubs by itself. After an
edit by hand, run `devmachine config sync`. A computer that clones the
repository needs a hub's address to fetch the rest: `device join --hub
http://<address>:7533`, or `config sync --hub` on a computer already set up.
What was committed before the split stays in the history, so keep the
repository private. [Versioning your
configuration](../how-it-works/versioning-your-configuration.md#splitting-the-private-layer-out)
has the details.

## 7. Let one workspace work in others (optional)

A workspace can be allowed to start sessions, or run commands, in other
workspaces through the hub, so an agent in one can be driven from your phone
and reach the rest:

```sh
devmachine workspaces delegate barauna --to dev,pessoal --can run
```

The list lives on the hubs, not in Git, and `--remove` takes it away. See
[Delegates](../how-it-works/delegates.md).

## A server where you only have an account

A machine whose owner gives you one account and no administrator, such as a
client's server, is added with `devmachine machines add --access account
--user <account>`. devmachine then runs sessions, commands and apps in that
account and nothing on the system; a sentinel needs an administrator, so it
is reached over SSH. `machines elevate` and `machines restrict` change the
level later.

## Taking it back

- `devmachine sentinel uninstall`, on the machine, removes its service and
  key; `devmachine auth rm main` stops trusting it.
- `devmachine hub undeploy main` removes a hub. Clients go back to SSH by
  themselves when no hub answers.
- `devmachine device self <machine>` or removing the device file restores
  what `self: true` says.
- `devmachine config join` puts the private layer back into `config.yml`.
