# Devmachine Remote

Devmachine Remote lets a program that is not at your computer do part of
what the CLI does: read the machines, the workspaces and their sessions, and
start, type into, read and end a session. `devmachine remote serve` is the
program that answers. This page says where it runs, what
protects it, and why it stops where it does.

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

Give it an account of its own, used for nothing else. That account needs:

- the CLI;
- a copy of your configuration, which is a Git repository you can clone;
- an SSH key the workspaces accept.

It needs no token from your keychain. `remote serve` has no call that reads one.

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
   for `/v1/health`.

The transport is HTTP because the callers are a phone app and agents, which
speak it natively. Another protocol would not be safer: the tailnet already
encrypts every packet between the two devices, and `tailscale serve` adds TLS.

## Why it stops at sessions

`remote serve` has no call for `sync`, `expose`, `dns`, `credentials` or `run`. Those
change how a machine is set up, need tokens from your keychain, and are the
commands you approve one at a time. Keeping them out means the second
computer never holds those tokens, and a stolen token for `remote serve` cannot
rebuild or publish anything.

Typing into a session is still real power. Text sent to a shell runs as a
command in that workspace, with what that workspace's account can do. Treat
the token for `remote serve` as you treat an SSH key to your workspaces.

## Each call reads the configuration again

`remote serve` holds nothing in memory between calls. A `git pull` in its copy of
the configuration takes effect on the next call, with no restart. It also
never writes to the configuration, so there is one place where it changes:
your own computer.
