---
description: "Start and drive sessions in your workspaces from a phone or an agent, while your own computer is off."
category: Workspaces
level: Intermediate
needs:
  - "A machine that stays on, inside your tailnet"
  - "A workspace on another machine"
related:
  - build-on-devmachine-remote.md
  - keep-sessions-running.md
  - claude-code-remote-control.md
  - headscale.md
---
# Reach your workspaces while your computer is off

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

Devmachine Remote is a second computer that answers for you. A phone app, a
script or an agent calls it over HTTP inside your tailnet, and it starts,
types into and reads tmux sessions in the workspaces you let it reach. Your
own computer can be asleep.

This guide sets one up, lets it reach a workspace, and makes the first call.
[Devmachine Remote](../how-it-works/devmachine-remote.md) explains what
protects it, and the [Remote API](../reference/remote-api.md) lists every
call. [What to build on Devmachine Remote](build-on-devmachine-remote.md)
shows six things to make with it: a phone app, a page of your own, a
shortcut, an agent that hands out work, a script and a display.

**You need:**

- A machine that stays on and that the internet cannot reach, such as a
  computer at home or at the office. It is in your configuration and in your
  tailnet. Below it is called `office`. Do not use a server with a public
  address: whoever broke into it would hold a way into your workspaces.
- A workspace somewhere else that the Remote will reach. Below it is `acme`,
  on the machine `main`.

## 1. Make the Remote

Give it a workspace of its own, used for nothing else:

```
devmachine workspaces new devmachine-remote --machine office --packages devmachine-remote
devmachine sync --machine office
```

The sync installs the CLI in that account, makes an SSH key that never leaves
it, starts `devmachine remote serve`, and publishes its port inside your
tailnet with `tailscale serve`.

The port is published over HTTPS, which needs HTTPS certificates turned on
for your tailnet. Without them, publish it over HTTP instead; the tailnet
still encrypts every packet:

```
devmachine workspaces edit devmachine-remote --set devmachine-remote.publish=http
devmachine sync --machine office
```

## 2. Let it reach a workspace

A new Remote reaches nothing. Say which workspaces it may use:

```
devmachine remote allow acme
devmachine sync --workspace acme
```

`allow` writes the Remote's public key into the workspace's settings and
sends the Remote its list. The sync is what installs the key on `main`,
behind a gate: that key opens no shell, only the commands that drive
sessions, and only from the Remote's own address.

Run `devmachine remote allow` again for each workspace you want. A workspace
you never allowed cannot be reached, and the Remote is not even told it
exists.

## 3. Pair a client

Each program that calls has a token of its own:

```
devmachine remote pair phone
```

```
address  https://office.example.ts.net:7433
token    3f6c...
```

The token is shown this once; the Remote keeps only a hash of it. Put the
address and the token in the client.

For a client with a camera, such as a phone app, add `--qr`:

```
devmachine remote pair phone --qr
```

It draws the address and the token as a code to scan, under the two lines.
The code holds the token. Show it only where nobody else can see or record
your screen, and clear the terminal after you scan it.

## 4. Make the first call

From any device in your tailnet:

```sh
REMOTE=https://office.example.ts.net:7433
TOKEN=3f6c...

curl -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"name": "fix", "directory": "~/dev/acme-web", "command": "claude"}' \
  "$REMOTE/v1/workspaces/acme/sessions"

curl -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"text": "run the tests and fix what fails"}' \
  "$REMOTE/v1/workspaces/acme/sessions/fix/input"

curl -H "Authorization: Bearer $TOKEN" \
  "$REMOTE/v1/workspaces/acme/sessions/fix/screen"
```

The session is an ordinary tmux session. It shows up in the macOS app and in
`devmachine sessions` like any other, and you can open it from your computer
later.

## Day to day

| To | Run |
| --- | --- |
| See whether it is up, where it answers and what it reaches | `devmachine remote status` |
| Let it reach one more workspace | `devmachine remote allow <workspace>`, then `devmachine sync --workspace <workspace>` |
| Stop it reaching a workspace | `devmachine remote deny <workspace>`, then `devmachine sync --workspace <workspace>` |
| Add a client | `devmachine remote pair <name>` |
| Cut a client off, such as a lost phone | `devmachine remote revoke <name>` |
| Tell it about a change, such as a machine's new address | `devmachine remote push` |

`deny` and `revoke` take effect at once on the Remote. The sync after `deny`
is what takes the key out of the workspace.

## Only your own login

A token is enough to call. To also require that the caller is you, name your
tailnet login, as `tailscale serve` reports it:

```
devmachine workspaces edit devmachine-remote --set 'devmachine-remote.allow_logins=[you@example.com]'
devmachine sync --machine office
```

A call with a good token from any other login is then refused. Limit who can
reach the port at all in your tailnet's own access rules; the CLI cannot
write those.

## Moving the Remote to another machine

Nothing is copied. The new Remote gets a key and tokens of its own, and the
old one's stop working.

1. Make the new one: `devmachine workspaces new remote-two --machine <new machine> --packages devmachine-remote`, then sync that machine.
2. Let it in: `devmachine remote allow <workspace>... --remote remote-two`, then sync each of those machines. Both Remotes work from here on.
3. Pair your clients with it: `devmachine remote pair <name> --remote remote-two`.
4. Shut the old one out: `devmachine remote deny <workspace>... --remote devmachine-remote`, then sync, and `devmachine workspaces destroy devmachine-remote`.

## What a Remote can and cannot do

It can do, in the workspaces you allowed, what someone at a terminal in that
account can: text typed into a shell runs there. Allow only the workspaces
you would hand it a terminal in.

It cannot reach a workspace you did not allow, log in as the machine's
administrator, sync, publish a site, change DNS or read a secret from your
keychain. Those stay on your own computer.
