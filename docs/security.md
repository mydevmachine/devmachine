# Security

This page is the short version of who trusts whom in a devmachine network,
what a stolen piece gets an attacker, and what is left to you. The detail
behind each part is linked; the full design is in [The trust
registry](how-it-works/the-trust-registry.md).

## Who trusts whom

A network has four kinds of keys:

- **Devices**: your computers. A *principal* device can run commands in
  every workspace that has a sentinel. Each one keeps an Ed25519 key in its
  own state directory, outside the configuration. See [Devices and the auth
  file](how-it-works/devices-and-auth.md).
- **Hubs**: the always-on relays that the app and the CLI talk to. See [Hub
  and sentinels](how-it-works/hub-and-sentinels.md).
- **Sentinels**: one small service per machine that dials its hubs and runs
  what reaches it.
- **Delegates**: workspaces you let work in other workspaces, one by one. A
  stolen delegate's key reaches those and nothing else. See
  [Delegates](how-it-works/delegates.md).

**Today (v0.26.0)** the list of trusted devices is `auth.yml`, a file in the
configuration's git repository. Every hub follows that repository and trusts
what the file says within about a minute, without checking who wrote the
commit. So anything that can push to the repository can make its own key a
principal. Until that changes, keep every credential that can push to the
configuration out of your workspaces. `devmachine doctor` warns under
`configuration write` when a workspace's `gh` login or SSH key could push
there. See [Who can write to the
repository](how-it-works/devices-and-auth.md#who-can-write-to-the-repository).

**Next**, trust moves into a signed, append-only log that the hubs keep: [the
trust registry](how-it-works/the-trust-registry.md). It is in v0.26.0,
hidden and off by default, and a later release turns it on. With it, a commit
cannot add a device, and neither can a hub: only a principal's signature or
the recovery key's can. Every party pins the log's first entry (the
*anchor*) outside git, and a hub that rewrites or hides history is caught by
every device that has seen it.

## The recovery key

`devmachine auth registry init` makes a recovery key and shows its private
half once, as one line. Keep it **off your devices**: in a password manager
or on paper. The CLI never writes it to disk.

It can do anything a principal can, which is what you need when every device
is lost: add a new computer, remove a stolen principal (one principal cannot
remove another), or replace itself (`auth registry recover --rotate`, after
which the old line stops working).

Its use cannot go unnoticed. Every entry it signs is listed by `devmachine
auth list` under "Signed with the recovery key", and each hub announces it as
it takes the entry: a line in the hub's log and a `recovery` event on
`/v1/events?recovery=1`.

## Forks

Two principals writing to two hubs at the same moment can each make a valid
next entry, so the log forks. The hubs settle most forks by themselves, all
picking the same branch:

- a branch with a revocation (a `remove` or a recovery key rotation) wins over
  one without, so a stolen key cannot outrun the entry that revokes it;
- when both branches revoke, the one that **covers the other's revocations**
  wins: nothing the other removed is trusted at its end;
- otherwise the branch with the smaller hash wins.

The losing branch's entries are set aside, and the device that wrote one is
told the command that signs it again. Two branches that each revoke something
the other keeps are not merged: `devmachine doctor` fails and `devmachine
auth registry status` shows the hub as forked, until a principal runs
`devmachine auth registry resolve`. That keeps one branch and signs on top of
it every revocation of the other it lacks, so nothing that was removed comes
back.

## A hub cannot run its own commands

A sentinel that verifies the device (in v0.26.0, hidden and off by default)
stops trusting its hub for anything that changes a machine. The hub turns
each request into a typed operation and passes the device's signed request
beside it; the sentinel checks that signature against its own copy of the
registry, reads the operation from what the device signed, and runs nothing
else.

Past a cut-over date the owner sets (`sentinel deploy --hub-commands-until`),
the sentinel refuses the hub's own commands entirely, and a session's screen
and live stream answer only the device that asked for them, since a terminal
can hold secrets. Before the date the hub can still run commands as any
account, so the check protects nothing until it passes.

One path stays outside it: a hub falls back to SSH for a machine whose
sentinel is not connected, and a sentinel cannot refuse what never reaches
it. The hub's clone of the configuration holds no SSH key; do not give the
hub's account one for a machine that has a sentinel. See [Sentinels verify
the device](how-it-works/sentinels-verify-the-device.md).

## Adding a device

[Pairing](guides/pair-a-device.md) adds a device with a single-use link
whose secret the hub never sees: both screens show the same code, you approve
on the device that made the link, and `pair revoke` cuts a device off on every
hub at once. It is in v0.26.0, off by default; `auth join` and `auth add`
keep working.

## The sentinel's binary

The sentinel runs as root, so its binary is too valuable to leave writable.
`sentinel deploy` and `update` install it under
`/usr/local/libexec/devmachine` and stop when that folder, or any folder
above it, is not root's alone. A release downloaded on the machine is checked
against the release's `checksums.txt`. That catches a download broken or
swapped on the way. It does **not** catch a release replaced on GitHub, since
the checksums come from the same place.

## What a machine starts with

`setup` turns off password login only after it has proved your key works,
and each workspace runs in an account of its own, not as root. The
`firewall` package turns on `ufw` with SSH, HTTP and HTTPS open (and mosh's
ports when mosh is used). See [Setting up a server for the first
time](how-it-works/trust-bootstrap.md) and [Password
login](how-it-works/password-login.md).

One gap to know about: a Docker container published with `-p` goes **around**
`ufw`, because Docker writes its own firewall rules. Bind a container's port
to `127.0.0.1` and publish it with `devmachine expose`, or keep it off the
public interface some other way. See [Docker and
ufw](https://docs.docker.com/engine/network/packet-filtering-firewalls/#docker-and-ufw).
