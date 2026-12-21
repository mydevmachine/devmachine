# The trust registry

> **Status: in the release since v0.26.0, hidden and off by default.** The
> findings of a review of this design, in December 2026, are fixed, and a VM
> scenario (`network-trust` in [Development](../development.md)) proves it
> end to end. It is turned on in a later release. Until then the network
> trusts `auth.yml` as described in [Devices and the auth
> file](devices-and-auth.md), with the mitigation in [Who can write to the
> repository](devices-and-auth.md#who-can-write-to-the-repository).

This page states what the registry must guarantee, what it trusts, and how
each guarantee is met. The short version is [Security](../security.md).

## The problem it replaces

Today the list of trusted devices is `auth.yml`, a file in the
configuration's git repository. Every hub follows that repository with
`git fetch` and `merge --ff-only` and re-reads `auth.yml` on each request,
without checking who wrote a commit. Whoever can push to the repository can
add a principal, and within about a minute every hub accepts that key. A
principal can run commands in every workspace that has a sentinel.

Push access is wider than it looks: a workspace logged in with the owner's
GitHub account, the hub's own git key, a collaborator, a stolen GitHub
session.

## What it must guarantee

1. A commit pushed to the configuration's repository cannot add, change or
   remove a trusted device.
2. A compromised hub cannot admit a device.
3. A new computer is admitted by the approval of a principal already
   trusted, by the recovery key, or (phase 2) by a passkey registered for
   the network, and by nothing else.
4. A hub that rewrites or hides part of the history is detected by every
   device and every other hub that has seen it.

Non-goals: protecting a machine from someone who already has root on it,
protecting against a stolen principal key before it is removed, and hiding
which devices exist from a trusted device.

## The pieces

### The log

Trust is an append-only log of entries. Each entry is canonical JSON with:

| Field | Meaning |
|---|---|
| `seq` | position in the log, from 0 |
| `prev` | SHA-256 of the previous entry's canonical bytes, empty for `seq` 0 |
| `time` | when it was written (informational; never used to order) |
| `op` | `genesis`, `add`, `remove` or `rotate-recovery` |
| `device` | for `add` and `remove`: name, role (`principal` or `sentinel`), machine (for a sentinel), public key |
| `recovery` | for `genesis` and `rotate-recovery`: the recovery key's public half |
| `by` | the fingerprint of the key that signs the entry |
| `sig` | an Ed25519 signature by `by` over the canonical bytes of every other field |

The canonical bytes are the entry's JSON with keys sorted and no
insignificant whitespace, without `sig` (and without `recovery_sig`). A
signature covers the text `devmachine-trust-v1` and a newline followed by
those bytes, so a signature made for the log can never pass for a request
signature, or the reverse. The hash of an entry covers its canonical bytes
with its signatures. Keys are Ed25519 only.

An entry has no room for fields a verifier does not know: an earlier CLI
that drops one computes another hash and refuses the log, and says to update
the CLI, rather than trusting what it cannot read.

An entry is valid at its position when:

- `seq` is one more than the previous entry's and `prev` is its hash;
- `by` is either a principal trusted by the log up to the previous entry, or
  the recovery key in force at that point;
- the signature verifies;
- the signature is written the one way it can be (Ed25519, nothing after
  it, standard base64), since the hash covers its text and a second
  encoding would make the same entry look like another;
- the entry carries only the fields its operation uses;
- the change makes sense: an `add` does not reuse a trusted name or key, and
  never makes the recovery key a device; a `remove` names a trusted device;
  the last principal cannot be removed;
- a principal is removed only by itself or by the recovery key. A sentinel
  is removed by any principal. Without this rule one stolen principal key
  could remove every other principal, and remove again whatever the
  recovery key added back.

The set of trusted devices is whatever replaying the log from `seq` 0 gives.
Nothing else is consulted.

### The anchor

Entry 0, `genesis`, names the first principal and the recovery key, and is
signed by both: by the principal as `sig`, and by the recovery key in an
extra `recovery_sig` field. Its hash is the network's **anchor**.

The anchor is what every party pins, outside git:

- a device keeps it in its own state directory (`DEVMACHINE_STATE`), next
  to its key, when it creates the registry or joins it;
- a hub receives it on its command line at deploy (`hub serve --trust-anchor
  <hash>`), written into its service unit over SSH by `hub deploy`;
- a sentinel receives it the same way at `sentinel deploy`, so it can check principals itself.

A log whose entry 0 does not hash to the pinned anchor is refused whole.

The anchor alone does not say which branch to follow. A key that was trusted
once, such as a recovery key since rotated, still signs valid entries on a
branch that starts before it was revoked, and a hub or sentinel with no
entries yet would take the first such branch it is handed. So a deploy also
pins the **head**: the last entry the deploying device verified, as
`--trust-head <count>:<hash>`, where count is how many entries the log has
up to it. A hub or sentinel takes no log that does not hold that entry,
trusts nobody while its own copy does not hold it, and lets that copy give
way to one that does. A device that pinned an anchor but holds no entry yet
refuses to deploy.

### The recovery key

An Ed25519 key made when the registry is created. Its private half is shown
once, as a line meant for a password manager or paper, and never written to
disk by the CLI. It can sign any entry, including adding a principal when
every device is lost, and rotating itself (`rotate-recovery`, signed by the
old recovery key). Every entry it signs is shown by `devmachine auth list`,
under "Signed with the recovery key" (`recovery_uses` in JSON), and announced
by each hub as it takes the entry, in a line in the hub's log and as a
`recovery` event on `/v1/events?recovery=1`. Its use cannot go unnoticed.

### The hubs

A hub stores the log in its state directory (`trust.jsonl`, verified again
from the anchor every time it starts, and replaced whole through a synced
temporary file, so a crash leaves the old log or the new one) and serves it:

- `GET /v1/trust` returns the whole log (a request signed by a trusted
  device's key or a hub's);
- `POST /v1/trust` appends one entry (signed request; the entry itself is
  what is checked, not who sent it).

These paths are answered outside `hub serve --allow-login`: a sentinel or a
peer hub reads the log under a tailnet identity that is not the owner's, an
entry is checked by its own signatures whoever sends it, and the head names
no key.

A hub has no key that makes an entry valid: it verifies and stores. On a
`POST` it accepts the entry only if it is valid at the next position of its
own log, and answers `409` with its head otherwise, so the writer re-reads
and re-signs.

Before the genesis entry arrives, a hub with an anchor trusts nobody: the
first `POST` must be the entry that hashes to its anchor.

Hubs exchange logs: each one asks every other hub in `hub.yml` for its log
every minute, signing the request with its own key, and adopts entries it
does not have when they extend its own log validly. A hub's key opens only
`GET /v1/trust`, nothing else. `hub.yml` here only tells a hub *where* to look; whatever it
finds is verified from the anchor, so a changed `hub.yml` cannot inject
anything.

**Two writers at once.** Two principals writing to two hubs at the same time
can both produce a valid entry at the same `seq`. When a hub sees a peer's
log diverge from its own at some `seq`:

- a branch holding a `remove` or a `rotate-recovery` wins over one that does
  not. The writer of the other branch can pick its entry's hash by trying
  times, so a hash rule alone would let a stolen key always outrun the entry
  that revokes it;
- when both branches hold one, a branch that carries every revocation of
  the other wins: nothing the other removed is trusted at its end or signed
  any of its entries, and it ends on the same recovery key. When both carry
  each other's, the hash rule below picks, and the other branch's adds come
  back as orphans like any. Two branches that do not are not merged:
  each hub reports the fork in its log, `auth registry status` shows the
  hub as forked and `devmachine doctor` fails, until a principal runs
  `devmachine auth registry resolve`. That command keeps one branch (the
  device's copy, or the one `--keep <hub>` names) and signs on top of it
  each revocation of the other branch it lacks, asking for the recovery key
  when one of them removes another principal or rotates the key. It signs
  and checks every entry, and that the result settles every hub's log,
  before it sends any; rotating to the other branch's recovery key also
  needs `--yes`, after it names that key's fingerprint. A stolen principal
  cannot use this to come back, or to keep a device it added: a branch with
  entries it signed never carries the revocation of it;
- otherwise the branch whose entry at that position has the smaller hash
  wins, so every hub that sees both picks the same one.

The losing branch's entries are kept aside as **orphans**. The writer of an
orphaned entry learns of it (see below) and signs it again on top of the
new head.

### The devices

Each device keeps a verified copy of the log in its state directory. Every
command that reads trust (`auth list`, `hub get`, the app) fetches the log
from the hubs, verifies it from the anchor, and checks that it extends the
copy it has. A log that parted from the device's copy is merged by the same
fork rule the hubs apply, so a device whose own entry lost a fork follows the
network. It names the entry of its own that was dropped and prints the
command that signs it again, unless the winning branch removed that device;
it never signs it by itself, since the other branch may have revoked it on
purpose. A hub whose log is not valid from the anchor, or forks with both
branches removing a device, is reported by name, and its answers are
ignored. A hub cannot forge a branch: every entry on one must carry a
principal's or the recovery key's signature. It can only offer branches
principals signed, and a branch with a removal always wins over one
without.

A device that writes an entry sends it to every hub and checks, on the next
read, that each hub's log contains it.

### Admitting a new computer

1. The new computer runs `devmachine auth join --anchor <hash>`, with the
   anchor read off a trusted device (`devmachine auth registry status`). It
   pins the anchor and prints the command for a principal to run, with its
   key's fingerprint.
2. A trusted principal runs `devmachine auth add <name> --key <line>` (or
   approves in the app), which signs an `add` entry and sends it to the
   hubs. The two people compare the key's fingerprint through a channel they
   trust, as they would an SSH host key.
3. The new computer's next command fetches the log, verifies it from the
   anchor it pinned and finds itself in it.

When no principal is at hand, `devmachine auth registry recover --anchor
<hash>` reads the recovery key line, signs the `add` with it, sends it, and
forgets it. A computer not yet trusted cannot read the log, so it reads
where the log stands from `GET /v1/trust/head`, which answers the anchor,
the next position and the head's hash, and no key.

The same command removes a device with `--remove <name>`, which is how a lost
or stolen principal goes, since one principal cannot remove another. With
`--rotate` it replaces the recovery key: it makes a new one, signs the
rotation with the old, shows the new line once, and the old line stops
working. Neither needs `--anchor` on a device that pinned one.

### Phase 2: passkeys

A passkey would let a new computer be admitted with nothing but the owner's
phone. WebAuthn binds a passkey to a relying-party ID, a domain name, and
needs a page served over HTTPS under that name. Hubs answer on tailnet
addresses with no stable public name, so the choice is between:

- one relying-party ID for every network (for example the project's own
  site), with a static page that runs the ceremony and hands the assertion
  to the CLI on `localhost`; the assertion signs the hash of the proposed
  entry, so the CLI can check it was over its own challenge, but a
  compromised page could ask for an assertion over a different entry while
  the owner is using it;
- a relying-party ID under the network's own domain, which needs the owner
  to serve one page there.

This choice is still open, and passkeys are not implemented until it is
made. A machine without a screen never joins by passkey; it joins by
approval.

## Moving from `auth.yml`

- The registry is off until a principal runs `devmachine auth registry
  init`. That command shows the devices in `auth.yml`, asks once, writes the
  genesis entry (this device as the first principal, a new recovery key) and
  one `add` per other device, all signed by this device, and pins the anchor
  here. Nothing leaves the computer yet.
- `devmachine hub deploy <machine>`, run from a device that pinned an
  anchor, starts the hub with it and sends it the log. `devmachine auth
  registry push` sends the log to every hub; `auth registry status` says,
  per hub, whether its log is current, behind, ahead, forked, or rewriting
  history; `auth registry resolve` settles a fork the hubs cannot.
- The anchor is kept in a file of its own in the state directory,
  `trust-anchor`, not in `device.yml`, so an earlier CLI rewriting
  `device.yml` cannot drop it.
- Hubs keep trusting `auth.yml` until they are deployed with a trust anchor.
  `doctor`, on a device that pinned an anchor, names every hub still
  trusting `auth.yml` (check `trust registry`), because the weakness stays
  until the last one moves.
- Once `auth registry push` reaches every hub, `auth.yml` is frozen: its
  format becomes 2, it is kept for its history, and a CLI that knows the
  format refuses to write it and points at the registry. `sentinel deploy`
  trusts a new sentinel in the registry instead. A CLI from before the
  registry does not check the format and may still write the file, but no
  hub reads it any more, so that changes nothing.
- `auth join`, `auth add`, `auth rm` and `auth list` keep their names; with
  the registry on they write and read the log.

## Pieces used

Ed25519 signatures (Go's `crypto/ed25519`, through the SSH key format the
devices already use), SHA-256, and canonical JSON. No new cryptography.

## Open questions

The questions still open after the review, where a second opinion helps most:

1. The fork rule: revocations first, two revoking branches settled by
   hand, otherwise the smaller hash; orphans re-signed by their writer. A
   node is pinned to the head its deployer verified, so a branch that forked
   before it is never adopted; a device that joins with only the anchor is
   not pinned yet.
2. Removing a principal needs that principal or the recovery key. That
   makes a lost laptop a recovery-key event (`auth registry recover
   --remove`): is that the right trade?
3. The anchor pinned at deploy over SSH: is SSH (with the pinned host key)
   the right channel, given that the same SSH access can already replace
   the hub binary?
4. The recovery key's reach: it can do anything a principal can. Should it
   be limited to adding and removing principals?
5. Passkeys: which relying-party option, if either.
