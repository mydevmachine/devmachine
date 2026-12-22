---
description: "A new laptop, or one that replaces a lost one: one command clones the configuration, gets this computer trusted, and gives it keys of its own on every workspace."
category: Get started
level: Beginner
needs:
  - "Your configuration in Git, pushed to a private remote"
  - "Another trusted device to approve this one, or push access to the repository"
  - "For a split configuration, a hub's tailnet address"
related:
  - when-a-machine-dies.md
  - move-to-a-hub.md
  - logins-and-secrets.md
---
# A new or replaced computer

The configuration lives in Git and on the hubs, so a new computer needs no
copying from the old one: it clones what is shared, is trusted on a
principal's word, and makes keys of its own. No private key ever travels
between computers.

## One command

Install devmachine on the new computer, then:

```sh
devmachine device join git@github.com:you/devmachine-config.git \
  --name new-laptop --none --hub http://100.64.0.1:7533
```

- `--name` is how the network will know this computer; left out, it is the
  host name.
- `--none` says this computer is no machine of the configuration. If it is
  one (your own Mac, added with `machines add --self`), say `--self <name>`.
- `--hub` is needed when the configuration is split, since then the
  repository does not say where the hubs are. Any hub works.

To be approved from another device instead of by your push, make a ticket
there with `devmachine pair new` and add `--link '<the link it prints>'`:
the command shows a code, and the other device approves once the codes
match. Once the trust registry is on, `auth join` asks for the same kind of
approval: it prints the `devmachine auth add` to run on a trusted device.

## What it does

1. Clones the repository into the configuration folder, or uses the
   configuration already there.
2. Names the device and says which machine it is.
3. Asks to be trusted as a principal, then waits for the hub to agree.
4. In a split configuration, takes `private.yml` from the hubs.
5. For each machine, makes a key for this computer in the configuration's
   `keys` folder and asks the hub to add it to every workspace's
   `authorized_keys`. A machine that logs in through your SSH agent, such as
   1Password, needs nothing: the agent already follows you.

From then on `devmachine ssh <workspace>` and the hub's sessions both work
from here.

## What is left to you

- **Administrator logins.** A workspace cannot authorize a key for root, so
  the command prints, for each machine, a `devmachine run --machine <name>
  -- …` to run once from a computer that already reaches it.
- **Secrets.** They stay in the keychain of the computer that set them.
  `devmachine secrets list` names them; set each again here.

Run the command again at any time: a device already trusted is not asked
again, a key this computer already has is kept, and each workspace is asked
again to authorize it, which adds nothing when the line is already there. The
command fails, naming them, while any workspace has not authorized the key.

## A lost computer

Do the steps above on the new one, then stop trusting the old one from any
trusted device: `devmachine auth rm <old name>`, and remove its key lines
from the machines.
