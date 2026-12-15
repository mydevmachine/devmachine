# Devmachine Remote

> **Warning: install this only on a machine the internet cannot reach, and
> at your own risk.**
>
> A Remote holds a key that your workspaces accept. Put it on a computer at
> home or at the office, behind a router, reachable only through your private
> network. **Never install it on a server with a public address**, such as a
> VPS: whoever breaks into that server reaches every workspace you allowed,
> and can run commands in them.
>
> Devmachine Remote is something you choose to run. It widens how your
> workspaces can be reached, and no setting makes that risk zero. You are
> responsible for where you install it, who you pair with it, and which
> workspaces you let it reach. If you are not sure the machine is private,
> do not install it.

![A client calls the Remote inside your tailnet, and the Remote reaches the gate in each workspace you allowed](images/devmachine-remote.svg)

Devmachine Remote lets a program that is not at your computer do part of
what the CLI does: read the machines, the workspaces and their sessions, and
start, type into, read and end a session, and send a file to a workspace.
`devmachine remote serve` is the program that answers. This page says where it runs, what
protects it, and why it stops where it does.

The [Remote API](../reference/remote-api.md) lists every call it answers,
with an example of each. [What to build on Devmachine
Remote](../guides/build-on-devmachine-remote.md) shows what people make
with those calls: a phone app, a page of their own, a shortcut, an agent
that hands out work, a script and a display.

## Why it exists

The CLI works from the computer that holds your configuration and your keys.
When that computer is off, nothing can start a session in a workspace, even
though the machines are up. `remote serve` runs on a second computer that is always
on, so a phone or an agent can still reach the workspaces.

## Where to run it

Run it on a computer inside your tailnet that the internet cannot reach, such
as one at home or at the office behind a router. Do not run it on a server
with a public address: whoever breaks into that server would then hold a way
into every other machine.

Give it an account of its own, used for nothing else. The
`devmachine-remote` package sets that account up: the CLI, an SSH key made
there that never leaves it, the tokens of its clients, and the service that
keeps `remote serve` running.
[The guide](../guides/devmachine-remote.md) walks through it.

It needs no token from your keychain. `remote serve` has no call that reads one.

## The Remote is told only what it may use

Your configuration names every machine you have, what is installed on each
and how it is reached. A Remote gets none of that as it is. `devmachine
remote allow`, `deny` and `push` send it a copy cut down to three things:

- the workspaces that let it in;
- the machines those are on, with their addresses and port;
- the host key you trusted for each of those machines.

A workspace you never allowed is not in that copy, nor is its machine, nor
any package or setting. Someone who takes the Remote learns the workspaces it
could already reach, and nothing about the rest.

The host keys go with it so the Remote checks each machine against the key
you trusted. It never has to accept a key on its own, which is the moment a
machine in the middle would be let in.

The copy is sent from your computer, over your own login to the Remote's
account. The Remote has no access to your configuration's repository and
never writes to its copy, so there is one place where the configuration
changes: your own computer.

## What protects it

There are four layers, and each one alone would stop a stranger.

1. **It listens on loopback only.** `remote serve` refuses any other address. The
   port leaves the computer through `tailscale serve`, which puts it on the
   tailnet over HTTPS and nowhere else.
2. **The tailnet decides who reaches the port.** Limit it in your tailnet
   policy to the devices that should call.
3. **The caller's login is checked.** `tailscale serve` tells `remote serve` which
   tailnet login is calling. With `--allow-login`, any other login gets
   `403`. This is safe because of the first layer: only a program on the same
   computer could forge that header.
4. **Every call carries a token.** Without it the answer is `401`, including
   for `/v1/health`. Each client has a token of its own, so a lost phone is
   one `remote token rm` and the others keep working. The Remote keeps only a
   hash of each token, so reading its disk does not give a token back.

The transport is HTTP because the callers are a phone app and agents, which
speak it natively. Another protocol would not be safer: the tailnet already
encrypts every packet between the two devices, and `tailscale serve` adds TLS.

## Each machine decides what a Remote may do

A Remote logs in with a key of its own (`--identity`), never with yours. On
its own that key would open a shell in every workspace that accepts it, so
whoever stole the Remote would hold your workspaces.

The `devmachine-remote-gate` package turns that around. A workspace that has
it accepts the Remote's key only from the Remote's address, and only to run
the gate: a small program that knows a short list of commands (list the
sessions, start one, type into one, press keys in one, read one, end one, and
run one command) and refuses the rest. The key gets no
terminal, no forwarding and no file transfer, so a Remote started with
`--gate` answers `501` to a file. Start the Remote with `--gate`
and it speaks those commands.

This puts the decision on the machine being reached:

- A workspace without the package cannot be reached by a Remote at all. A new
  workspace starts out of reach.
- The list of Remotes a workspace answers is in your configuration, under
  that package's `remotes` setting. Take a Remote out and sync, and its key
  is gone from that workspace.
- The Remote never reaches the administrative account, so it cannot install,
  remove or reconfigure anything on the machine.

The gate chooses which accounts a Remote reaches. It is not a sandbox inside
an account: text typed into a shell runs with what that workspace can do,
including `sudo` or Docker when the account has them. Let a Remote reach only
the workspaces you would hand it a terminal in.

A machine that takes logins through Tailscale SSH does not read
`authorized_keys` for them, so the gate does not apply to a login that
arrives that way. A Remote must reach those machines through sshd.

## Why it stops at sessions

`remote serve` has no call for `sync`, `expose`, `dns` or `credentials`, and
runs nothing as the administrative account. Those
change how a machine is set up, need tokens from your keychain, and are the
commands you approve one at a time. Keeping them out means the second
computer never holds those tokens, and a stolen token for `remote serve` cannot
rebuild or publish anything.

Typing into a session is still real power. Text sent to a shell runs as a
command in that workspace, with what that workspace's account can do. Treat
the token for `remote serve` as you treat an SSH key to your workspaces.

## Each call reads the configuration again

`remote serve` holds nothing in memory between calls. A new copy sent by
`remote push` takes effect on the next call, and so does a token made or
taken away, with no restart.
