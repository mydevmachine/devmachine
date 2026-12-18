---
description: "Your server died or was wiped. Keep working on your other machines, put a new server in its place with one command, and sync it back to what it was."
category: Get started
level: Beginner
needs:
  - "Your configuration in Git, pushed to a private remote"
  - "A new server, with its root password"
related:
  - your-first-devmachine.md
  - move-to-a-hub.md
  - logins-and-secrets.md
---
# When a machine dies

Your configuration is the machine. Everything `sync` installed on it (the
packages, the workspaces, their tools, the sites you published) is written
down in `config.yml`, so a new server under the same name becomes the same
machine again.

We rehearsed this on a copy of a real setup: a VPS with nine machine
packages and two workspaces with fourteen packages each, rebuilt on a blank
virtual machine. `machines replace` took the new server over in 24 seconds,
and the first `sync` took six minutes. A smaller machine, essentials and
one workspace, came back in three minutes. Then it was the logins, which
only a person can do.

## Before it happens

Three things live outside the machine, and only you can keep a copy of
them. Do this today:

1. **Push the configuration.** `devmachine setup git` makes the folder a
   repository, and every change the CLI makes is a commit. Push it to a
   private remote. A configuration that exists only on the dead server, or
   only on a laptop that gets stolen, cannot rebuild anything.
2. **Keep your secrets somewhere else too.** Secrets you stored with
   `devmachine secrets set` live in this computer's keychain, never in Git.
   `devmachine secrets list` names them. Keep a copy in your password
   manager, so a new computer can `secrets set` them again.
3. **Back up the keys a machine made for itself.** A key generated on the
   server, such as the shared git key from `git-key`, dies with it. Save the
   private half in your password manager after it is made, or be ready to
   register a new one on GitHub.

Your code is the fourth thing, and you know how to keep it: push often from
every workspace.

## While it is down

Only the workspaces on the dead machine are gone. Everything on your other
machines keeps working, and `devmachine ssh <workspace>` still reaches them.

To keep working on a project from the dead machine, give its workspace
another machine and sync that one:

```
devmachine workspaces edit acme --machine studio
devmachine sync --machine studio
```

The workspace is created there with the same packages, and `git clone`
gets your code back. Move it back after the rebuild, or leave it.

**If the dead machine ran your hub**, nothing stops either. With a second
hub on another computer, every sentinel is already connected to it and
clients ask whichever hub answers. With no hub left at all, the CLI and the
app reach your machines over SSH, the way they did before you had a hub.
See [several hubs](../how-it-works/hub-and-sentinels.md#several-hubs).

## Put a new server in its place

Order a new server from your provider, or rebuild the old one from its
panel. You need its address and its root password.

**1. Read its fingerprint**, and compare it with the one your provider's
console shows, so you know you reached your own server:

```
devmachine machines scan --address 198.51.100.40
```

**2. Replace the machine.** It keeps the name, so every workspace, package,
setting and published app still points at it:

```
devmachine machines replace main --address 198.51.100.40 --fingerprint SHA256:…
```

It asks for the root password once, installs the machine's key, proves it,
turns password logins off and installs Ansible. Nothing in the
configuration changes until that worked. A `tailscale:main` entry stays in
the address list, and answers again once the new server joins your tailnet.

**3. Sync it.**

```
devmachine sync --machine main
```

**4. Deliver the secrets** this computer keeps:

```
devmachine credentials push --machine main
```

**5. Do the logins again.** `doctor` lists every one that is missing, with
the command for each:

```
devmachine doctor --machine main
```

```
warn  credential: gh              missing: run `devmachine login gh`
warn  credential: acme/claude     missing: run `devmachine login claude --workspace acme`
```

A login is a browser or a device code, so nobody can do it for you. See
[why a login cannot be automated](../how-it-works/why-a-login-cannot-be-automated.md).

**6. Join the tailnet again**, if the machine was on one, then sync once
more: a package that publishes a service in your tailnet waits for the
tailnet before it installs.

```
devmachine login tailscale --machine main
devmachine sync --machine main
```

If the machine was an exit node, approve it again in the Tailscale admin
console. The new server is a new device there.

## What is still yours to do

These live outside the configuration, so `sync` cannot bring them back:

- **DNS, when the address changed.** A name you pointed at the old public
  address still points there. `devmachine dns status app.example.com` shows
  it, and `devmachine dns add app.example.com A 198.51.100.40` moves it.
- **Your provider's firewall**, if it has one in its own panel. It is
  separate from the machine's own firewall, which `sync` restores.
- **Deploy keys.** A workspace with an SSH key of its own gets a new one on
  the new server. Add its public half to each repository again.
- **A hub that ran on it.** Run `devmachine hub deploy main` again, then
  `devmachine sentinel deploy <machine>` for every machine, and remove the
  old hub's deploy key on GitHub.
- **Anything you installed by hand.** `sync` adds what the configuration
  says and never touches the rest, so whatever you installed outside it is
  gone with the old server. Next time, put it in a package:
  `devmachine packages new`.

## Practise it

Rehearse on a machine on your own computer, where breaking it costs
nothing. `devmachine machines create-local` makes one with a root password,
the way a new server arrives, so `replace` and `sync` run exactly as they
would on the day. See [try it on your own computer first](a-local-vm-with-lima.md).
