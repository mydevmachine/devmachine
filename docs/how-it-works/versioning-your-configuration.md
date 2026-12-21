# Versioning your configuration

`devmachine setup git` turns `<config>/` into a git repository, so it can
live in a private remote, be reviewed, and be restored. It never runs on
its own.

## What is committed, and what never is

| Path | Holds | Committed |
| --- | --- | --- |
| `config.yml` | machines, workspaces, packages, settings | **yes** |
| `packages.lock` | the resolved package versions | **yes** |
| `known_hosts` | public SSH host identities you approved | **yes** |
| `AGENTS.md` | rules for a coding agent working in this folder | **yes** |
| `private.yml` | in a split configuration: addresses, logins, placement, routes, domain | **never** |
| `keys/` | private SSH keys | **never** |
| `secrets.json` | the keyring fallback, in the clear | **never** |
| `cache/` | downloaded package trees | **never** |
| `history.log` | what was run, against which host | **never** |
| `logs/` | what each command printed, and how it ended | **never** |
| `chats/` | the local copy of your chats | **never** |
| `*.env` | anything a package staged | **never** |
| `state/` | what each machine was last seen to run | no: it is read again on the next sync |
| `packages/.install-*` | a package being fetched from a git address | **never**: a fetch a Ctrl-C cut short is swept after an hour |

`config.yml` holds hostnames and usernames, which is exactly why the
remote must be private — and why the command says so out loud rather
than assuming you worked it out. Unless you split it (below).

## Splitting the private layer out

`devmachine config split` shows which fields would move, and with `--yes`
moves them out of `config.yml` into `private.yml`. The moved fields are each
machine's `hosts`, `user`, `port`, `key`, `agent_key`, `self` and
`password_login_keep`, each workspace's `machine`, `user` and `routes`, and
`domain`, `dns_provider` and `ssh_aliases_path`. `private.yml` is
ignored, refused by the guard, and written `0600`. `config.yml` keeps the
rest, comments included, and refers to machines and workspaces by name.
Every command reads both files as one configuration, and every change goes
back to the file where it belongs.

A package setting moves too when its package calls the variable private
(`private: true`, see [the package format](../reference/package-format.md#private)):
an address allowed to call a service, a host name, a login server. Every
other setting, and the `credentials` answers (`machine` or `own`, never a
value), stay in `config.yml`. `private.yml` lists the settings it holds
under `private_settings`, and once it holds one, or the hubs' addresses, it
says `format: 2`, so a
CLI from before stops and asks to be updated instead of reading a
configuration with those settings missing. Run `config split` again after a
package starts calling a setting private: it moves the ones the private
layer does not hold yet. Every hub must read format 2 first.

A hand edit that would lose or hide private data is refused, so nothing is
read over in silence. That covers a machine or workspace renamed in
`config.yml` but not in `private.yml`, and a private field pasted back
into `config.yml`. The error names the entry or the field. The guard also
refuses to commit a `config.yml` that holds a private field again. Split
adds `private.yml` to an older `.gitignore`, and `setup` refuses to write a
new configuration over an earlier `private.yml`.

The first machine of a split `config.yml` is named
`update-the-devmachine-cli`. A CLI from before the split stops there,
because that machine has no address. Without the guard, an older CLI would
read the shareable half and act on it. Update every computer, and every hub,
before you split.

Some things the split does not do:

- It does not rewrite history. What was committed before is still there, so
  start a fresh repository if other people will read it.
- Without a hub, `private.yml` lives only on this computer. Back it up.

### With a hub

The hubs hold the private layer, and each computer keeps a copy in
`private.yml`.

- **The split** needs every hub up and on a release that can hold it, and
  refuses otherwise. The hubs get the private layer first. They keep using the
  configuration they had until you push the repository with `devmachine hub
  sync`.
- **The hubs' addresses** leave `hub.yml` too, once every hub can find the
  others in the private layer (it lists `private.hubs`). `hub.yml` keeps each
  hub's name and key and says `format: 2`, and `private.yml` holds where each
  hub answers. A CLI from before stops at it and asks to be updated. Run
  `config split --yes` again after updating the hubs if the split left them.
- **Another computer** runs `devmachine hub sync`, then `devmachine config
  sync --hub <address>`, which takes the private layer from that hub; from
  then on it knows every hub's address. It must be a trusted
  principal ([Devices and trust](devices-and-auth.md)).
- **A change** made with the CLI goes to the hubs when the command ends. After
  an edit by hand, run `devmachine config sync`. If no hub answers, the change
  stays on this computer, the command says so, and the next one tries again.
- **Two computers changing it at once** are joined field by field. When both
  changed the same field, nothing is written and the error names the field.
  Comments in `private.yml` are lost in a join.
- **Two versions made apart**, by computers that reached different hubs, are
  settled the same way everywhere: one stays, and the computer that finds out
  keeps the other in a file and says where.

Each version is signed by the computer that made it and names the version
before it. A hub stores it and cannot write one: hubs and computers refuse a
version no trusted principal signed, and a hub that lost the newer versions
does not take a computer back. A hub's client token does not open it.

Other hubs copy it with their own key, which `hub.yml` lists. So whoever can
push to the repository can add a hub there and read the private layer: write
access to the repository is still worth guarding.

The hub reads the private layer to answer for your machines, so it is not
hidden from the hub, or from the root account of the machine it runs on.

When you remove a device with `devmachine auth rm`, the computer you run it on
signs the private layer again in its own name. If that device had changed
something this computer never took, `config sync` stops and says so, and
`config sync --replace` puts this computer's version in its place. The removed
device may still have the copy it took.

`devmachine config join` puts the fields back into `config.yml` and removes
`private.yml`. With hubs, push it with `devmachine hub sync`, and they go back
to reading everything from the repository.

## Why the remote must be private

`config.yml` names every machine you run: its address, its admin login,
which workspaces live on it. Nothing in it lets somebody in, but it is a
map of your infrastructure, and a public repo is a map handed to whoever
finds it.

`devmachine setup git` offers to create the remote itself with `gh repo
create --private`, so the moment somebody chooses to publish this
directory is the moment they should not have to remember the flag.

## Why the `.gitignore` comes first

The order is: write `.gitignore` → `git init` → `git add` → guard →
commit.

Written after `git init`, there would be a window where `git add -A`
could pick up `keys/id_ed25519` or `secrets.json` before anything
excludes them. That window can be milliseconds, and the result is
permanent: a private key in a commit is not undone by removing it at the
tip. See
[troubleshooting](../troubleshooting.md#i-already-committed-a-key) if
that has already happened. Writing the file first removes the window
instead of shrinking it.

## The guard, and why it refuses rather than warns

Every commit this feature makes stages everything, checks what actually
got staged, and refuses if any of it is a path that must never be
committed. A warning printed above a commit that already happened is a
warning nobody reads — refusing before the commit is the only version
that matters.

The check is a closed list of paths — `keys/`, `secrets.json`, `cache/`,
`history.log`, `logs/`, `*.env`, `packages/.install-*`, `chats/`,
`private.yml` — not a scan for things that look like a token,
because the CLI wrote every one of these paths itself: nothing else
lands in the configuration folder.

## Why the CLI writes its own commit messages

Every write the CLI makes — `machines add`, `workspaces new`, `sync`
locking a machine's packages — commits itself, with a message the
command chose, such as `chore(config): add machine box`. A history is
only useful if every entry can be trusted to say what actually ran. A
commit message a language model wrote by looking at a diff is a guess
dressed as a fact; a commit message the CLI wrote is a report — the
command that ran is the only thing that could have written that exact
line.

The auto-commit never fails the command that triggered it: a broken
signing key, for instance, is written to `history.log` instead, and the
configuration change stands.

## Secrets never enter this history, by a different route

A secret's value never lives in the configuration folder — it is kept
in the OS keychain (`devmachine secrets set`), with `secrets.json` as the
fallback with no keychain, already in the first `.gitignore` this command
writes.

`devmachine secrets example` lists the `<NAME>=` a machine's packages
need, with no value — the *shape* of what a machine needs, safe to
review or hand to somebody else.
