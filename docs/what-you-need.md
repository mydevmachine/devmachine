# What you need

Two things, and the rest is optional. This page says what each optional
piece unlocks, so you add one when you want what it gives and not before.

## Required

- **A computer to run the CLI from**: macOS, Linux, or Windows through
  WSL 2. The Mac app is optional on top of it.
- **A machine it can reach over SSH**, as root or as an admin with
  passwordless `sudo`: a VPS you rent, an old laptop or Mac, or a virtual
  machine on your own computer (`devmachine machines create-local`). It
  runs Debian, Ubuntu, Arch Linux or macOS. See [supported
  systems](supported-systems.md).

That is enough for everything devmachine is for: `setup`, `sync`,
workspaces, coding agents, sessions, scheduled tasks, `ssh`, `run`,
`tunnel`, uploads and downloads, and rebuilding a machine from your
configuration. All of it goes over SSH to the address in `config.yml`.

## Optional, and what each one gives you

| Add | What it gives you | Without it |
| --- | --- | --- |
| A private Git remote for the configuration | A backup, history, and a second computer that uses the same setup. Needed to [rebuild a machine](guides/when-a-machine-dies.md) after losing this computer. | Everything works; the configuration lives only here. |
| A domain | Apps at `app.example.com` with HTTPS (`expose`). | `devmachine tunnel` opens an app on your own computer, unpublished. |
| A private network: Tailscale, Headscale, WireGuard, a LAN | A second way in when the public address is down; a machine behind a router (a home or office computer) reached from anywhere; `mosh`; publishing a home machine through a VPS (`expose --via`). | Machines are reached at their public address. A machine with none is reachable only on its own network. |
| Tailscale itself | The pieces built on a tailnet: [a hub](guides/move-to-a-hub.md) with sentinels, [Devmachine Remote](guides/devmachine-remote.md) for a phone or an agent, the `connectors` package. | Everything above this table still works. |

## Do I need Tailscale?

No. devmachine never requires it, and `setup` only asks, with no as the
default. The core, from the first `setup` to a rebuilt machine, runs over
plain SSH.

You need a private network of some kind when a machine has no public
address, like a Mac at the office behind a router, or when you want a way in
that does not depend on the public one. Any network your computer can reach
the machine on works: put its address first in `hosts:`, and devmachine
falls back to the next one when it is down. See [reaching your
server](concepts/reaching-your-server.md).

You need Tailscale itself for the network features that run on a tailnet:
the hub, Devmachine Remote and the `connectors` package. Each one publishes
a service with `tailscale serve`, so it answers inside your tailnet and
nowhere else. That is the point: these services start sessions and run
commands, and the internet must not reach them. If you skip Tailscale, you
skip them, and nothing else changes.

## Your configuration is the part to keep

The machine can be replaced; the configuration is what rebuilds it. Keep it
in Git with a private remote, keep a copy of your secrets in a password
manager, and a dead server is a new server and one
`devmachine machines replace`. See [when a machine dies](guides/when-a-machine-dies.md).
