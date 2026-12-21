# Delegates

A delegate is a workspace that may work in other workspaces you name. An agent
in one workspace can then look at what is running in another, start a session
there, send it a prompt or run a command, without your computer being on.

```sh
devmachine workspaces delegate alice --to bob,carol --can run
```

You need a [hub](hub-and-sentinels.md), because everything a delegate does
goes through one, and a sentinel on `alice`'s machine, which puts the CLI
there. Every hub that is up must run a release that knows delegates; one that
does not is named and left out.

## What it may do

| `--can` | Allows |
| --- | --- |
| `read`, the default | list sessions, read and follow what they show |
| `sessions` | that, and start, type into and end sessions |
| `run` | that, and run commands and send files |

**`sessions` is nearly `run`.** Typing into a shell runs a command. Only `read`
is a real limit on what happens in the other workspace, and even then a screen
may show a secret.

A delegate acts as the other workspace's own account. If that account has
`sudo` or is in the `docker` group, so does the delegate, in practice.

## What it cannot do

The hub refuses everything that is not on a short list of calls, so a delegate
cannot:

- reach a workspace you did not name, or a machine's administrator;
- read your machines, your configuration or the private layer;
- run `sync` or change a machine;
- pass its access on, or raise its own level.

Workspaces are named one by one. There is no "all", so a production workspace
is only in the list when you write its name.

## Delegates of delegates

If `alice` works in `bob`, and `bob` works in `carol`, then `alice` reaches
`carol` by asking `bob` to do it. The command says so before it asks you to
confirm.

## From inside

`alice` gets a skill, `work-in-other-workspaces`, that an agent there finds in
its next session. It uses these commands, which you can use too:

```sh
devmachine delegate list
devmachine delegate sessions bob
devmachine delegate new bob work --directory ~/dev/acme-web --command claude
devmachine delegate send bob work 'run the tests and fix what fails'
devmachine delegate screen bob work
devmachine delegate run bob 'git -C ~/dev/acme-web status --short'
```

## How it is kept

`alice` makes a key of its own, and the private half never leaves its account.
The list of delegates is part of the private layer the hubs hold
([with a hub](versioning-your-configuration.md#with-a-hub)), signed by the
computer you ran the command on. It is not in your repository, and it works
whether or not the configuration is split.

The hub checks the list on every request, and its log names the delegate. If
the computer that signed the list stops being trusted, its delegates stop
working until another trusted computer signs the list, which `devmachine auth
rm` does.

A hub from before delegates does not know the key and refuses it. With the
[device check](sentinels-verify-the-device.md) on, which is off by default, a
sentinel past its cut-over runs only what a principal signed, so it refuses
delegates.

## Taking it away

```sh
devmachine workspaces delegate            # who works where
devmachine workspaces delegate alice --remove
```

It takes effect at once on every hub that answers, and ends a stream the
delegate has open within seconds. A hub that was down copies the change from
another one, and the command names it. A session or a program the delegate
started keeps running: end it yourself if you do not want it.

Removing or destroying a workspace takes it out of the list, on both sides.

If two computers change the list while each reaches a different hub, the list
keeps only the access that both versions gave. Until a computer of yours runs
`devmachine workspaces delegate` with both hubs up, a hub may still follow the
other version, so run it after removing a delegate while a hub was down.

After a hub joins or leaves, run the `delegate` command again, so the workspace
learns the new address.
