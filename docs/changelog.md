# Changelog

What changed in each release of the CLI and the macOS app, newest first.
App releases are headed `App vX.Y.Z`. Only changes you can see are here;
tests, CI and internal work are left out. The full list of commits for each
CLI version is on the [GitHub releases
page](https://github.com/mydevmachine/devmachine/releases).

To get the latest version, see [Upgrade](upgrade.md).

## App v0.22.0 — 2026-12-22

### Fixed

- **A link with a title opens in a local session after the pane comes
  back.** Links such as the ones Claude Code prints under a title (an
  artifact, a pull request) turned into plain text once a local pane was
  shown again. The app now carries zmx 1.0.2, which keeps them, and still
  reaches every local session the previous version started, so updating
  closes none.

## App v0.21.0 — 2026-12-22

### Added

- **Links you use every day sit on the Preview tab.** An Essentials list
  under Tunnels opens GitHub, Slack, Linear, Vercel, Cloudflare, MDN and npm
  in one click, beside your session or in the browser, the same way a port
  does.

### Fixed

- **"Continue with Google" works in the in-app browser.** Sign-in buttons
  that open their window from a script, like Google's, did nothing. Their
  window now opens as a tab.

## v0.29.0 — 2026-12-22

### Added

- **A machine can be "this account only".** `machines add --access account
  --user <account>` adds a server where you have one account and no
  administrator: devmachine installs its key there, changes nothing else,
  and makes the account a workspace for sessions, commands and apps.
  `sync`, `setup`, system packages, new workspaces, `expose add` without
  `--via`, and `run` or `ssh` without a workspace refuse there, with why and
  what to do instead. `machines elevate` and `machines restrict` raise and
  lower a machine without adding it again. Every existing machine stays
  administered, and `machines list` and `--format json` (`access`) show the
  level.
- **`devmachine device join <repository>` brings a new computer in.** It
  clones the configuration, names the device, asks to be trusted (with a
  pairing `--link` or `auth join`), takes the private layer from the hubs,
  makes this computer's own key for each machine and has every workspace
  authorize it through a hub. It prints what is left: administrator logins,
  to authorize from another computer, and secrets to set again. Guide: "A new
  or replaced computer".
- **A machine's key is found on another computer.** When `key:` names a path
  that only exists on the computer that added the machine, the key of the
  same name in this configuration's `keys` folder is used.

## v0.28.1 — 2026-12-21

### Fixed

- **Editing settings right after `packages pin` works.** In a split
  configuration, `machines edit` and `workspaces edit` refused with "cannot
  tell whether the settings of … are private" until the new release was
  downloaded by something else. They now download it themselves.

## App v0.20.0 — 2026-12-21

### Added

- **The app runs on Intel Macs.** One download works on Apple Silicon and
  Intel, on macOS 14 or later. Earlier versions opened only on Apple
  Silicon.
- **The app is open source under the MIT license**, like the CLI and the
  packages. The licenses of the parts other people wrote are inside the app.

## v0.28.0 — 2026-12-21

### Added

- **Package settings that are addresses leave the repository.** A package
  can mark a variable `private: true`, and in a split configuration its
  setting lives in `private.yml` and on the hubs, not in `config.yml`.
  `config split` moves the ones already set, also on a configuration split
  before, and `machines edit` and `workspaces edit` put a new one there. A
  `private.yml` that holds settings, or the hubs' addresses below, says
  `format: 2`: update every computer and every hub first, since an older CLI
  stops at it.
- **The hubs' addresses leave the repository.** In a split configuration,
  `config split --yes` moves each hub's address out of `hub.yml` into the
  private layer, which every hub and computer holds. `hub.yml` keeps the names
  and keys, as format 2. A new computer takes the layer with `devmachine config
  sync --hub <address>`, and `config join` puts the addresses back.

### Fixed

- **`packages rm` says "would remove" and asks "Remove …?"**, not "remov".
- **No false warning after a change that commits nothing.** With a nested
  repository in the configuration folder holding a file of its own, a command
  that changed nothing in the repository printed "the configuration was not
  committed". The CLI now checks that nothing is staged, whatever language git
  speaks.

## v0.27.1 — 2026-12-21

### Fixed

- **`devmachine update` upgrades a machine when a workspace has no tmux.**
  The new version was put in and answered, but the check that proves it could
  not read a workspace's error, so the previous version went back with
  `cannot unmarshal object`. A workspace that cannot be reached still stops
  the upgrade, and the message now says why.
- **The command reference names every flag.** `hub events --machine-stats`,
  `--ports` and `--git`, `machine setup --yes`, `packages new --kind`, and
  `update --check`, `--binary` and `--rollback` were missing from it, and
  `update` did not mention its network step. A test now fails
  when a command's section does not name one of its flags.

## v0.27.0 — 2026-12-21

### Added

- **The hubs hold the private layer.** `devmachine config split` now works
  with hubs: addresses, logins, workspace placement, routes and domains leave
  the repository, and the hubs hold them, signed by the computer that changed
  them last. `devmachine config sync` brings them to another computer, and
  changes made on two computers are joined field by field. Every hub must run
  this release before the split.
- **Delegates.** `devmachine workspaces delegate alice --to bob,carol --can
  run` lets the workspace `alice` work in the workspaces you name, through the
  hub, at one of three levels: `read`, `sessions` or `run`. An agent in `alice`
  gets a skill for it and uses `devmachine delegate`. The hub refuses it
  everywhere else, and `--remove` takes the access away at once.

### Fixed

- **A machine on your computer keeps its key after a restart.** A VM made
  by `machines create-local` deleted root's SSH key and turned password
  login back on at every boot, so the next `sync` was refused. It now does
  that on its first boot only. A VM made by an earlier CLI keeps the old
  behavior: create it again.
- **`packages add` refuses a package on the wrong kind of target.** A
  workspace package on a machine, or a machine package on a workspace, was
  written to the configuration and only `sync` refused it. `packages add`
  and `workspaces edit --add` now stop first and print the command to use.

## v0.26.0 — 2026-12-21

### Added

- **Machine readings and ports as events.** A sentinel reads its machine
  every second and the hub sends `machine_stats` (in the `devmachine-app`
  package's shape) and `port` events on `/v1/events?machine_stats=1&ports=1`
  as soon as a shown value changes or a port opens or closes, and nothing
  while nothing changes. Sentinels list `events.stats` and `events.ports`,
  so a client keeps its own timer for one that does not.
- **Repository events.** `/v1/events?git=1` sends a `git` event within about
  a second when a repository a session works in moves (a commit, a checkout,
  staging, a fetch), naming the repository and what moved. Sentinels list
  `events.git`.
- **Pairing, off by default.** `devmachine pair new` prints a single-use
  link and QR code, `pair join <link>` on the new device sends only its
  public key, both screens show the same code, and `pair approve`, on the device that
  made the ticket, trusts it.
  `pair revoke` cuts a device off on every hub at once. The hub needs
  `hub serve --pairing`, hidden and off by default for now.
  `pair new --machine <name>` prints one line that enrolls a machine with no
  SSH from you: once approved, the machine runs its sentinel as a service.
- **Follow a session live.** `GET /v1/workspaces/{w}/sessions/{s}/stream`
  sends the session's screen, then what it prints as it prints it, in one
  open request, through a sentinel or over SSH, and `devmachine hub follow`
  shows it in your terminal. Following leaves the session detached, so a
  waiting agent's bell still shows. The screen call is unchanged.

- **A sentinel per workspace.** `sentinel deploy <machine> --workspace
  <name>` runs a sentinel as that workspace's account, without root, and
  the hub sends the workspace's requests to it. The machine's sentinel keeps
  answering for everything else until you retire it, and `sentinel deploy
  <machine> --every-workspace --retire-root` moves a whole machine off root.
  See [A sentinel per
  workspace](how-it-works/hub-and-sentinels.md#a-sentinel-per-workspace).

- **Session events on the hub.** `/v1/events?sessions=1` (or
  `?workspace=`) sends `session` events when a session is created, ends or
  changes, each with an id to resume from and a revision per workspace.
  `/v1/events/snapshot` gives the current sessions and the id to open the
  stream from. A client gets a session list with one open request and no
  polling. Clients that ask for nothing get the same stream as before.
- **`devmachine config split`** moves addresses, logins, workspace placement,
  routes and the domain out of `config.yml` into `private.yml`, which never
  goes in git, so the repository no longer maps your network. It shows the
  plan first, refuses while hubs read the repository, and `config join`
  undoes it. A CLI from before the split stops at a guard machine instead
  of acting on half the configuration.
- **Capabilities.** `/v1/health` lists what the server can do
  (`capabilities`), each sentinel lists what it can do in its heartbeat, and
  `/v1/machines` shows it as `sentinel_capabilities`. The hub no longer sends
  a sentinel an input it does not list, and the error names the machine to
  update. A side that sends no list is an earlier release and is handled as
  before.
- **Sentinels that verify the device**: [Sentinels verify the
  device](how-it-works/sentinels-verify-the-device.md). With a pinned trust
  registry, `sentinel deploy` turns on a sentinel's own check of the asking
  device, and the hub sends that sentinel typed operations with the device's
  request beside them; past a cut-over, a session's screen is read only for
  the device that asked. Hidden and off by default for now.
- **The trust registry**: [The trust
  registry](how-it-works/the-trust-registry.md) moves trust out of git into a
  signed, append-only log the hubs keep, with a recovery key whose every use
  shows in `auth list`, and `auth registry resolve` for a fork the hubs
  cannot settle. Hidden and off by default for now, behind `auth registry`
  and `hub serve --trust-anchor`.

- **`doctor` warns when a workspace can push to the configuration.** The
  hubs trust whatever `auth.yml` says in the configuration's repository, so a
  workspace whose `gh` login or SSH key can push there can make its own key
  a principal. `doctor` now asks GitHub, as each workspace's account, and
  warns under `configuration write`. [Who can write to the
  repository](how-it-works/devices-and-auth.md#who-can-write-to-the-repository)
  says what to give a workspace instead.

### Fixed

- **The sentinel's binary is checked and kept root's.** `sentinel deploy`
  and `update` check a release they download on the machine against the
  release's `checksums.txt`, which catches a download broken or swapped on
  the way. They also stop when `/usr/local/libexec/devmachine`, or a folder
  above it, is not root's alone, and say how to fix it: the service runs that
  binary as root.
- **A sentinel no longer talks to a public address over plain http.**
  `sentinel install`, `sentinel deploy`, `pair join` and `hub join` refuse
  a hub URL that is a public IP address with `http://`, since anyone on the
  way could read and change what the hub sends the machine. Use the hub's
  tailnet address, or `https`. A host name is taken as given. A sentinel
  already running for one keeps running.
- **A sentinel's first beat is no longer lost.** A hub answered a sentinel's
  connection before it was ready for its beats, so the first one, with the
  machine's figures, was sometimes dropped and they showed up to 20 seconds
  late.

## v0.25.0 — 2026-12-19

### Added

- **Send a file to a workspace through the hub.** `POST
  /v1/workspaces/{workspace}/files` sends a file on `remote serve` and
  `hub serve`; the hub hands it to the machine's sentinel when one is
  connected, over SSH otherwise. A signed request signs the file's SHA-256,
  and the file is only put in place when its size and hash match. Sentinels
  from an earlier release answer `501` until `devmachine update` upgrades
  them. See [the Remote API](reference/remote-api.md).

  `remote serve --gate` takes no files.
- **`devmachine update` upgrades the network.** After the sync check, a new
  step plans each machine whose hub or sentinel runs an older version, and
  the same one question applies it: hubs first, each machine's new binary
  next to the old one, the hub and then the sentinel restarted and proven to
  answer through a hub, and the previous version put back on any machine
  that does not. Sessions keep running, an offline machine is picked up next
  time, and nothing needs to be done by hand. `update --check` prints the
  plan without changing anything (`--format json` for the app), `update
  --rollback <machine>` puts the previous version back, and `doctor` notes a
  machine still on an earlier version. See [Upgrading an existing
  network](guides/upgrading-an-existing-network.md).

### Changed

- **The docs index** groups each section's pages under subheadings.

## v0.24.0 — 2026-12-18

### Added

- **`machines replace`.** Puts a new server in place of one that died or was
  rebuilt: new address, new host key, root password once. The machine keeps
  its name, workspaces, packages and settings, so `sync` builds it again. See
  [when a machine dies](guides/when-a-machine-dies.md).
- **What you need**, a page that says what devmachine requires (a computer
  and a machine over SSH) and what a domain, a private network or Tailscale
  each add.

### Fixed

- **SSH aliases of another configuration** are no longer overwritten when a
  second configuration (a scratch copy, a test) writes to the same file. It
  says so and leaves them alone.
- **One machine with no trusted host key** no longer stops the SSH aliases
  of every other machine: its workspaces are skipped until it is trusted.
- **`machines add --no-aliases`** now writes no aliases at all.

## v0.23.1 — 2026-12-18

### Fixed

- **Reinstalling a sentinel or a hub on a Mac** no longer fails with
  "Bootstrap failed: 5" and leaves it stopped.
- **A machine that cannot download the release** now says so and asks for
  `--binary`, instead of a bare `tar` error.

## App v0.19.0 — 2026-12-18

### Added

- **Settings → Hub.** Explains what a hub is and walks through it in three
  steps: trust this Mac, run a hub on the machines you pick, and put a
  sentinel on each machine. Each step shows its state, runs the CLI in the
  background and shows the output. Needs CLI v0.23.0. See [Move your
  network to a hub](guides/move-to-a-hub.md).
- **Each machine's sentinel on Home.** A machine's card says when its
  sentinel is online, and the app follows the hub's events instead of
  asking every machine.
- **A one-time offer on Home** for a network without a hub, with "Set up"
  and "Not now".

## v0.23.0 — 2026-12-18

### Added

- **Hubs and sentinels.** A hub answers for your whole network, and each
  machine runs a sentinel that keeps one connection open to it, so your
  computer stops logging in to every machine to read its sessions and stats.
  Everything is optional: a machine without a sentinel is reached over SSH
  as before. See [Move your network to a hub](guides/move-to-a-hub.md) and
  [The hub and its sentinels](how-it-works/hub-and-sentinels.md).
  - `devmachine hub deploy <machine>` runs a hub on a machine of yours,
    published on its tailnet address. Run two, and one keeps answering
    while the other is off. `hub status` lists them, `hub undeploy` removes
    one.
  - `devmachine sentinel deploy <machine>` installs the sentinel and points
    it at every hub. The machine opens no port.
  - `devmachine device` gives each computer its own key, and `devmachine
    auth` says which devices the hubs trust. Requests are signed both ways,
    and a sentinel runs only what its hubs signed for its own machine.
  - `devmachine hub get` and `hub events` call the hub with this device's
    key. The hub also serves `/v1/openapi.json`, `/v1/config`, `/v1/boards`,
    `/v1/widgets` and `/v1/apps`, so another client can draw what the app
    draws.

## App v0.18.0 — 2026-12-17

### Added

- **Delete erases selected text on the line you are typing.** Select part
  of a shell command or a coding agent's prompt and press Delete: the
  selected text goes, as in a text field. Only text before the cursor is
  erased, and only on the cursor's own line; anywhere else, and with ⌥, ⌘
  or ⌃ held, Delete reaches the program as before.

## App v0.17.0 — 2026-12-15

### Added

- **Apps in the sidebar.** Your own apps and your packages' apps sit
  after the built-in places: web pages that stay logged in, boards, and
  screens the app draws from YAML. Add, edit and remove them with the plus
  at the end of the sidebar, ⌘K → "Add App…", or a right click on an app.
  An app with no icon shows its site's favicon, or its initials. Needs CLI
  v0.22.0. See [Apps](apps/index.md).
- **Views screens** are drawn by the app in its own controls and theme:
  lists with search, filters and groups, detail panels, forms of several
  steps, confirms, and a sign-in that finishes in the browser. A long list
  loads a page at a time as you scroll, and a button that changes one row
  changes only that row. Before a screen of yours, or of a third-party
  package, runs anything, the app asks you.
- **Turn the Pull requests page off.** Settings → "Enable Pull requests
  page" hides the page and its place in the sidebar.

### Fixed

- A widget with a grid stays inside its card at every text size.

## v0.22.0 — 2026-12-15

### Added

- **Apps.** A place of your own in the macOS app's sidebar, after the
  built-in ones. An app opens one screen: a web page that stays logged in,
  a board of widgets, or a screen the app draws itself from YAML. See
  [Apps](apps/index.md).
  - `devmachine apps add <name> --url <address>` makes a web app. Each one
    keeps its cookies under a profile of its own, so you sign in once, and
    two apps can be signed in to the same site as two people. `--chrome=false`
    shows the page without the browser's bar.
  - `devmachine apps add <name> --board` makes a board app: a page of Home
    with a place in the sidebar, filled with `widgets add --page`.
  - `devmachine apps edit`, `remove` and `list` change, remove and list
    them. With no `--icon`, the app draws the site's favicon, or the
    title's initials.
  - **Views screens**: tabs, lists, detail panels, forms and buttons,
    described in one YAML file and fed by commands that print JSON. A list
    can read a page at a time and search and filter at its source, and an
    action can answer with the one row it changed. `devmachine apps data`
    and `apps run` read a source and run an action the way the app does,
    and `apps schema` prints the whole format.
  - A package ships apps with `apps:` in its `package.yml`. A views screen
    in a package runs the package's own commands on the machine that has
    it. See [ship an app in a package](apps/apps-in-a-package.md).

## App v0.16.0 — 2026-12-11

### Added

- **Group the session list your way.** Settings → Appearance → "Group
  sessions by" has three choices. Workspaces is the list as it was.
  Machines puts each machine's workspaces under its name. Projects drops
  the workspace headers: you make the groups, and the list is "All" (every
  session in no project) and then each project. A session goes to a project
  from its menu, local sessions too, and a whole workspace can go to one,
  so its new sessions land there. Each row shows which workspace it is
  from. The "+" on a project starts a session in the workspace you pick.
- **Focus the list on the workspaces you are working in.** A workspace's
  menu has "Focus on this workspace", and the list then shows only the
  focused ones until you show the others again. The choice is kept.

### Changed

- **A preview is a tab** in the session's strip and takes the terminal's
  place. "Show beside the terminal" (⇧⌘↩) puts it next to the terminal
  instead, and the choice is kept.

### Fixed

- The fill under a tab you point at stays inside the rounded group.

## v0.21.0 — 2026-12-09

### Added

- **`devmachine remote pair --qr`** draws the Remote's address and the new
  token as a code to scan, so a phone app pairs without typing. The code
  holds the token: show it only where nobody else can see your screen.

## v0.20.0 — 2026-12-09

### Added

- **Devmachine Remote.** A second computer that stays on answers for you, so
  a phone app, a script or an agent can start, type into and read sessions
  in your workspaces while your own computer is off. It is reached over HTTP
  inside your tailnet, with a token for each client. Install it only on a
  machine the internet cannot reach, and at your own risk. See
  [the guide](guides/devmachine-remote.md) and the
  [Remote API](reference/remote-api.md).
  - `devmachine remote allow` and `deny` choose which workspaces a Remote
    reaches. A workspace you never allowed cannot be reached, and the Remote
    is not told it exists.
  - `devmachine remote pair` and `revoke` give a client its own token and
    take it away. The Remote keeps only a hash of each token.
  - `devmachine remote status` says whether it is up, where it answers, and
    what it reaches.
  - It needs two packages: `devmachine-remote` on a workspace of its own,
    and `devmachine-remote-gate` on each workspace it reaches, which `allow`
    adds for you. On the workspace, the Remote's key opens only the gate's
    commands, never a shell, and only from the Remote's own address.
- `devmachine sessions new`, `send`, `screen`, `keys` and `kill` drive a
  session without opening it: start one, type into it, read what it shows,
  press keys such as `C-c` or `Escape`, and end it. See
  [sessions](reference/commands.md#sessions).

### Fixed

- A login with a private key file no longer answers that the SSH agent has
  not approved the key. There is no agent to wait for, and the first command
  after a pause failed for it.

## App v0.15.0 — 2026-12-07

### Added

- **⌘+ and ⌘− change the text size** without opening Settings. With the
  keyboard in a terminal they change the terminal font, one point at a
  time, in every open terminal. Anywhere else they change the app font
  size, 5% at a time. Both are saved at once. View → Default Text Size puts
  the default back. See
  [App keyboard shortcuts](reference/app-keyboard-shortcuts.md#text-size).

## App v0.14.1 — 2026-12-07

### Changed

- **Quieter session rows.** A session whose turn ended shows a green dot
  beside its age instead of a boxed Done row, and a running one keeps its
  spinner and label without a box. The open session is drawn in the theme's
  accent, so it is the one row that stands out. A session that needs you
  keeps its box.

### Fixed

- With the session list closed, the rail at the window's left edge takes
  clicks again. The closed list lay unseen over it and took them.

## App v0.14.0 — 2026-12-04

### Added

- **A new look, on by default.** The sidebar, the centre and the context
  panel are separate rounded panels, the interface is set in Geist, and
  cards, sheets, the command palette and the update cards sit on raised
  glass. Settings → Appearance → Panels turns it off and joins the columns
  again.
- **A rail of places** at the window's left edge: Home, Sessions, Chats,
  Schedule, All in one, PRs, Stats, Publish and Settings. A dot on Sessions
  says one is waiting for you.
- **Session states in the sidebar.** A row says Running while its agent
  works, Needs you when it asks, and Done when a turn ended while you were
  elsewhere. Open the session and Done goes away.
- **A pull requests page**, with filters and a search.
- **Stats for every machine** on one page: a card each with its load as a
  line, and the machine's own page behind Details.
- **Scheduled opens on the next seven days**, each run at its hour. A
  task's detail shows tiles and a bar per run.
- **The Git tab commits, pulls and pushes.** Pull is fast-forward only and
  push asks first. The Files tab is a tree with a letter beside each
  changed file.
- **The Preview tab** shows each published site as a live thumbnail, and
  the listening ports on a card.
- **All in one** is a wall of session tiles coloured by state, with the
  session that waits on a card across the top.
- Home's background can be an image file from this Mac.
- Home's summary greets you by the part of the day and says how many
  sessions need you.

### Fixed

- A Home widget's edge is easy to catch when you resize it, and the pointer
  no longer flickers there.

## v0.19.1 — 2026-12-04

### Fixed

- `devmachine sessions` says a coding agent is busy while it writes to its
  terminal. It read only the keys you typed, so an agent working alone,
  with subagents or on a long task, read as idle. In the macOS app this is
  what marks a session Running.

## App v0.13.1 — 2026-12-03

### Added

- While you hold a widget on Home, a dashed line marks the limits of the
  canvas and a solid line marks where the widget will land.

### Changed

- A Home widget resizes from its left, right and bottom edges and from its
  corners. The resize icon is gone, and a double click on an edge puts the
  widget back to its own size.

### Fixed

- Home or All in one in its own window stays there after you quit and open
  the app again, on the display you left it on, and full screen is
  remembered.
- A file field in a web widget opens the file picker.

## App v0.13.0 — 2026-12-02

### Added

- **All in one**, a new page in the sidebar for what your coding agents
  ask. It reads the screen of every Claude Code session and shows the ones
  waiting for you as cards, questions first, oldest first. Answer or skip a
  card and the next one comes up. Under them, a tile per session says
  whether it is working, waiting, ended or idle.
- Home and All in one can each live in their own window, for a second
  display: View → "Open Home in Its Own Window", or the same from ⌘K.
  "Move … to the Next Display" sends it round your displays, and closing
  the window brings the place back.
- Several Homes. The dots under Home turn the page, and "+" makes a new
  one. A sideways swipe, the arrows at the sides, ⌃⌘← and ⌃⌘→ turn it too.
  Right click a dot to rename, move or delete a page, or drag a dot to
  reorder. A page you have seen stays in memory, so coming back reloads
  nothing, and only the page on screen runs its widgets.
- Themes. Every colour in the app comes from a theme, picked in Settings →
  Appearance → Theme. Three ship: Obsidian (the default), Campfire and
  Daylight, which is light. A package can carry more.
- Control widgets, each a tile to press: a **button** that runs a command
  (with `hold: true`, only after a one second hold), a **toggle** that
  shows on or off and runs its on or off command, a grid of **buttons**, a
  **slider** that sets a number, a **select** that marks the current
  option and runs the one you choose, and a **launcher** that opens a web
  page, a session or a workspace and runs nothing. One approval covers
  every command of a toggle, a button grid, a slider and a select.
- Dashboard widgets: **stat** (one big number, its change over a window
  and its history), **progress** (a value against a goal, as a ring),
  **uptime** (a status history as a strip, with the share of checks up),
  **grid** (one coloured cell per item), **top** (a sorted list with
  bars), **time series** (one value over 1h, 24h or 7d) and **heatmap**
  (activity by day, and by hour when wide).
- A **log** widget keeps the last lines that match a pattern, marks the
  matches and counts them.
- Agent widgets for Home, in the "+" gallery: **approvals** (the sessions
  waiting for you, with their options), **sessions** (every agent session
  by state), **agent tokens** (today and the last seven days, by agent and
  model), **scheduled tasks** (each task's next run and how its last run
  ended), **quick prompt** (send one prompt as a new chat) and **pull
  request checks** (each open pull request by the state of its checks,
  failing first). In the approvals widget an answer goes out only after a
  tap on Confirm, unless the option plainly refuses.
- A web widget can drop its border and title and be the page alone.

### Changed

- Widget engine 1.9. A widget that needs it shows "Needs a newer app" on an
  older app.

## v0.19.0 — 2026-12-02

### Added

- Home in the macOS app can have several pages. `--page <name>` on
  `devmachine widgets add`, `remove` and `set` reaches a page other than
  the first, and `add --page` makes the page when it does not exist.
  `devmachine widgets pages` lists them.
- Themes for the app. A package carries themes in a `themes:` folder, from
  the packages release or from your own configuration.
  `devmachine themes list` shows them, `themes validate` checks them and
  says what is wrong and on which line, and `themes schema` prints the
  format.
- Widget engine 1.9, with new views for a `widget.yml` or a board:
  - Controls: `button` (with `hold: true`, it runs only after a one second
    hold), `toggle`, `buttons`, `launcher`, `slider` and `select`. One
    approval covers every command of a toggle, a button grid, a slider and
    a select. A slider's value is never pasted into a shell line.
  - A source kind `none`, which reads nothing, for `buttons` and
    `launcher`.
  - Dashboards: `stat`, `progress`, `uptime`, `grid`, `top`, `timeseries`
    and `heatmap`.
  - `log`, which keeps the last lines that match a pattern.
  - Six views the app draws itself: agent approvals, agent sessions, agent
    usage summary, scheduled tasks, quick prompt and pull request checks.
  - `border: false` on a `web` view draws the page alone.

### Changed

- A `widget.yml` that uses anything engine 1.9 added must say
  `requires: {engine: ">= 1.9"}`. `devmachine packages validate` refuses
  one that still lets an older app try.

## App v0.12.1 — 2026-11-13

### Fixed

- Clicking a tab in the strip above the terminal did nothing, or worked
  once and then stopped until you clicked the terminal. The strip sits
  under the window's title bar, which took the click. Each tab, its × and
  the + now take their own clicks, and a right click on a tab offers Close.
  The empty part of the strip still moves the window.

## App v0.12.0 — 2026-11-05

### Changed

- A file opened from ⌘P or the Files tree is a tab in the strip above the
  terminal, and shows in the terminal's place, the way a session tab shows
  its terminal. Before, it opened in a pane beside the terminal with a tab
  strip of its own. The session tab brings the terminal back as it was;
  another session, or Home, puts the file away and its tab waits. Closing
  the file tab on screen moves to its neighbour, as closing a session tab
  does. The pane beside the terminal keeps the preview tabs only.
- The viewer keeps what the last 8 tabs read, so coming back to a file is
  instant; Reload reads it again.

### Fixed

- Opening a large markdown file froze the app for seconds; the same for
  large text and code. The viewer now lays a file out in pieces as they
  come on screen: 130 KB of markdown opens in about 100 ms, and 1 MB the
  same.
- Copying from a terminal brought text nobody could see, from when the
  pane had been wider. Lines are cut to the pane's width when it changes
  and before a copy.

## v0.18.0 — 2026-11-03

### Added

- `dns add` takes every record type a site needs: `MX`, `SRV`, `NS` and
  `CAA` join `A`, `AAAA`, `CNAME` and `TXT`. A value is written the way a
  zone file writes it, `10 mail.example.com` for MX or
  `10 5 5060 sip.example.com` for SRV, and is checked before any provider
  is asked.
- `dns add --append` adds a value next to the ones a name already holds,
  for two mail servers or a round-robin, and says what it sits next to.
  Without it `dns add` still makes the name hold exactly the one value,
  and says what it replaces.
- `dns add --ttl` sets how long a resolver may cache the record.
- `dns list` shows every record type in the zone, not only the four the
  CLI could write.
- The Hostinger, Cloudflare and GoDaddy provider packages carry all of
  this; a provider from before `--append` is refused for it with a note to
  run `devmachine update`.

## App v0.11.0 — 2026-10-27

### Changed

- The tab strip above the terminal shows only the tabs of the workspace you
  are in. A session of another workspace brings that workspace's tabs; Home
  shows none. The other tabs stay open and come back with their workspace.
- ⌘W closes the tab on screen and nothing else: the session keeps running,
  the same as the tab's ×. With a file open beside the terminal, ⌘W closes
  that file's tab first. Ending the session is now ⇧⌘W, or End Session… in
  the Session menu, the sidebar and ⌘K. Before, ⌘W asked to end the session
  while × only hid the tab, which read as two different closes.

## App v0.10.2 — 2026-10-24

### Fixed

- ⌘ and a click on a web address in a terminal often did nothing. The app
  only opened addresses a program had marked as links, and a multiplexer
  loses that mark as soon as it repaints the screen, so the same address
  worked one moment and not the next. A firm press on a trackpad swallowed
  the click too. Now ⌘ or ⌥ and a click opens any address on screen, in a
  local session and on a server, and a plain click still reaches the
  program under it.

## App v0.10.1 — 2026-10-22

### Fixed

- After the Mac wakes, 1Password's SSH agent is locked and every login fails
  with "agent refused operation" or "communication with agent failed". The
  app read that as the machine refusing the login, stopped asking until
  Retry, and filled the sidebar with "The server refused the login" cards
  while the sessions were running fine. It is now one quiet card for the
  whole sidebar: nothing turns red, the sessions you had stay listed, and
  the machines are asked again on their own when you come back to the app,
  when the network returns, or after three minutes.

## App v0.10.0 — 2026-10-22

### Added

- Settings → Appearance → Tabs: "Show open sessions and files as tabs". A
  strip above the terminal lists every session you opened this run, with
  its coding agent's icon, and every file you looked at from one, plus a +
  for a new session. Closing a tab only takes it off the strip; the session
  keeps running.
- A click on a workspace's name in the sidebar folds its sessions away and
  shows how many there are; right-click has Collapse and Expand. The choice
  survives a relaunch.

### Changed

- The sidebar starts with Workspaces, Chats and Schedule as three rows,
  always on screen, the current one lit. The dropdown is gone; ⌘1, ⌘2 and
  ⌘3 still switch. The section label under them carries Refresh and +: New
  session (with New workspace… in its menu), New chat, or New task.
- A session's coding agent icon is smaller and sits on the name line, so the
  branch or folder under the name has the room to itself.

### Fixed

- The tabs at the top of the context panel (Context, Preview, Files, Git)
  and its close button take clicks again. They never did: the panel's list
  sat over them.

## App v0.9.1 — 2026-10-21

### Changed

- Update and Relaunch now updates the CLI, the packages pin and the skills
  first, then installs the app and relaunches, all in one dialog. A new app
  never starts against a CLI that is too old for it. If the CLI update
  fails, the app is left as it is, and the dialog shows the error and an
  "Update only the app" button.
- While an app update waits, the CLI and packages cards hide, and the app
  card says what else it will update.

## App v0.9.0 — 2026-10-21

Needs packages v57 to offer GoDaddy. Every other change works with CLI
v0.17.0.

### Added

- Publish shows a full page to pick a DNS provider when a machine has none
  and nothing is published yet: Cloudflare, GoDaddy, Hostinger, and any
  provider a later packages release adds. Pick one, paste its token, and the
  app installs it, syncs it and delivers the token.
- Settings → DNS providers: every provider on each machine with its state.
  Replace a token, set Hostinger's zones, push again, or remove a provider.
  Publish has a DNS providers button once one is ready.

### Changed

- The Published apps page is now called Publish.
- With apps already published and no DNS provider, Publish keeps the list
  and shows a Set up DNS bar above it.
- Saving a provider's token asks before it syncs the machine.
- Removing a provider keeps its token when another machine still uses it.

### Fixed

- Setup finishes before Home opens, and Home asks to finish setup when the
  CLI is missing.

## v0.17.1 — 2026-10-21

### Added

- GoDaddy as a DNS provider: `packages add godaddy` (packages v57). A
  Personal Access Token that may read your domains and change their DNS
  records is enough.

## App v0.8.0 — 2026-10-20

Needs CLI v0.17.0 for the CLI's log in Help → Logs and for the 1Password
approval prompt after a wake. With CLI v0.16.0 everything else works.

### Added

- Help → Logs opens the app's log, the CLI's log, or saves every log in
  one zip to attach to a report. The app always keeps a log, with secrets
  taken out, at `~/Library/Logs/Devmachine/app.log`.

### Changed

- Add machine reads the server's key by itself. It logs in with a password
  or an SSH key, and asks for the password right there when the key is
  refused.
- First setup downloads the packages release and checks the machine before
  it says all set. A failed download is tried three times. Home is never
  blank after setup.
- The window first opens at 1280×800 or larger, so the sidebar and Home
  fit side by side.

### Fixed

- A server that refuses the login no longer gets this Mac banned. The app
  stops every automatic login to that machine and says so, until you press
  Retry or change the machine's settings.
- After a wake the sidebar waits for the network and shows reconnecting in
  grey, instead of going red. When 1Password waits for your approval, the
  app asks you to approve the key.
- Home widgets stay on the canvas, keep a usable minimum size, and move
  when dragged by their top strip.
- The top lines of a terminal select text again, instead of moving the
  window.
- Full screen no longer shows a grey band at the top. The sidebar header,
  workspaces and Context tabs stay at the top of the screen.

## v0.17.0 — 2026-10-20

### Added

- The CLI keeps a log at `<config>/logs/devmachine.log`. A command that
  changes a machine writes its whole output there, with secrets taken out.
  When it fails, its last line says where the log is. `devmachine logs
  path` prints the file's path. See [the CLI's log](how-it-works/the-cli-log.md).
- `sessions` answers `login-waiting` when the machine accepted the key and
  1Password, or another SSH agent, waits for your approval, as after a
  wake. It logs in once per machine and user, and keeps that login open
  while it waits.

### Fixed

- `setup` writes `config.yml` only once the key logs in. A run that stops
  before that leaves nothing behind that keeps retrying a refused key.
- "connection refused" from a machine that answered before now says the
  server may be blocking your address after failed logins (fail2ban). See
  [troubleshooting](troubleshooting.md#connection-refused-on-a-machine-that-answered-before).

## App v0.7.4 — 2026-10-19

### Fixed

- The app no longer crashes after you send a message from the quick chat
  panel (⌃⌥Space). The panel no longer shows tooltips; the main window
  keeps them.

## App v0.7.3 — 2026-10-16

Needs CLI v0.16.0 and packages v55 for Finish setup. v0.7.1 and v0.7.2
were never published.

### Fixed

- The quick chat panel (⌃⌥Space) grows with the app's font size, instead
  of cutting its card at both sides.
- Scheduled: Run now shows the task as running in the list and the
  sidebar right away, and its result when it ends, without a refresh.
- Scheduled: setting up a workspace for the first time shows its real
  steps above the New task sheet, and says it only happens once.
- Scheduled: a setup that fails shows what failed, with Try again, and a
  workspace whose setup did not finish offers Finish setup.
- A workspace whose first sync is running shows one quiet line in the
  sidebar instead of the card asking for a sync.
- An update could lose part of the command's output while reading it.

## v0.16.0 — 2026-10-16

### Added

- `devmachine sync --workspace <name>` applies one workspace — its
  packages, skills, shared logins, extensions and routes — on the machine it
  lives on, and leaves the machine's own packages and the other workspaces
  alone. On a machine with many workspaces it takes minutes instead of half
  an hour. See [syncing one workspace](how-it-works/syncing-one-workspace.md).

### Fixed

- `scheduled` reports a setup that did not finish (the package is on the
  workspace but its program is not on the machine) as `setup-incomplete`,
  with the command that finishes it, instead of a raw shell error. `scheduled
  add` finishes such a setup on its own.
- A failed sync names the first task that failed and its message, without
  repeating the whole shell command.

## App v0.7.0 — 2026-10-16

Needs CLI v0.15.0 for chats and Ask, and packages v54 for the Ask widget.
With an older CLI the app asks you to update it.

### Added

- Chats: a fast chat with the Claude or Codex you are already logged in to,
  on any workspace or this Mac. No API key: it uses your own subscription.
  Chats are read only. Pick the coding agent and the workspace for each
  chat; the list keeps them by day, with search, rename and delete.
- Quick chat from any app: press ⌃⌥Space for a floating panel, type, and
  the answer streams right there. ⌘↩ opens it in the app. The shortcut can
  be changed in Settings → Chats.
- Ask, in a session's Context tab after Links: ask a side question about
  the running session without typing into it. Each question reads what the
  session just did. Clear deletes the thread.
- The sidebar title is now a menu: Code (⌘1), Chats (⌘2) and Schedule
  (⌘3). Schedule lists your scheduled tasks in the sidebar.
- New session and New chat rows at the top of the sidebar (⌘N).
- Chats start Claude in the background while you type, and show what is
  happening ("Connecting to…", "Starting Claude…", "Claude is thinking…").
  MCP servers are off by default for speed; the MCP chip turns them on.
- A tool Claude refused for lack of approval shows as a blocked line.
- [Keyboard shortcuts](reference/app-keyboard-shortcuts.md) for the whole
  app, also listed under ⌘? in the app.

### Changed

- A taller title bar: the sidebar toggle sits on the window buttons' line,
  and Home's wallpaper runs to the top edge.
- The Context, Preview, Files and Git tabs sit on the window buttons' line.
- Scroll bars are thin and show only while scrolling, everywhere in the
  app.
- Menus for the mode, coding agent and workspace work with the keyboard and
  VoiceOver.

## v0.15.0 — 2026-10-16

### Added

- `devmachine chat`: chat with the Claude or Codex you are already logged
  in to, on a workspace or on this computer. No API key: it runs your own
  subscription. Chats are read only. `send`, `list`, `show`, `rename` and
  `delete`, with answers streamed as JSON lines. A chat without a project
  runs in `~/chats` on your default workspace. See
  [chats](how-it-works/chats.md).
- `devmachine chat session` keeps Claude running between messages, so a
  follow-up starts answering in about 2 seconds instead of waiting for
  Claude to start again. The macOS app uses it.
- `devmachine chat ask --session S`: ask about a running coding session
  without typing into it. Every question reads the session's current
  transcript, so it sees what the session just did. `--serve` keeps it warm.
- Chats start without MCP servers, hooks and plugins, which makes them
  several seconds faster. `--mcp`, or `config set chat.mcp true`, turns them
  on.
- New settings: `chat.default_workspace`, `chat.folder`, `chat.harness` and
  `chat.mcp`, set with `devmachine config set` and `unset`.
- Widget engine 1.8: the `ask` widget, after Links in the session's Context
  tab.

## App v0.6.0 — 2026-10-16

Needs CLI v0.14.0 and packages v53 for scheduled tasks. With an older CLI
the Scheduled page asks you to update it.

### Added

- Scheduled: a page for tasks that run on their own in a workspace, on a
  schedule, with this Mac off. A task runs a shell command, or a prompt for
  Claude or Codex with the model and permission mode you pick, in the
  folder you choose. Create, edit, pause, delete and Run now, with each
  run's status and output. Open it from the clock in the sidebar, the menu
  bar or the palette. The first task in a workspace sets it up for you. See
  [scheduled tasks](how-it-works/scheduled-tasks.md).
- Settings → Machines and the Packages picker show each machine's system,
  and a package shows the systems it runs on; one that does not run on a
  machine's system cannot be added to it.
- The font size in Settings previews live while you move the slider.

### Fixed

- A workspace that was never synced is not asked for its sessions, and a
  refused login pauses only that workspace, trying again a little later
  each time.
- Dropping files on the Files tree shows the upload card while it runs,
  not only the notice at the end.
- The sidebar's refresh button asks a machine that did not answer again,
  instead of doing nothing.

## v0.14.0 — 2026-10-16

### Added

- `devmachine scheduled`: tasks that run on their own in a workspace — a
  shell command, or a prompt for Claude or Codex — once, hourly, daily, on
  weekdays, weekly or monthly, in your timezone. `list`, `add`, `edit`,
  `pause`, `resume`, `rm`, `run` (run now), `runs`, `log` and `harnesses`,
  all with `--format json`. Each workspace runs its own tasks from one timer,
  so they run with your computer off. The first `add` in a workspace sets up
  the new `scheduled` package. See
  [scheduled tasks](how-it-works/scheduled-tasks.md).

### Fixed

- `sessions` lists a Mac's tmux sessions when its ssh login sets no UTF-8
  locale. Before, the list came back empty and the app closed the pane.
- A shared ssh connection that died while the computer slept is dropped
  after about 10 seconds, instead of making every command wait for minutes.
- `sessions` reports a refused login as `login-refused`, not `unreachable`.

## App v0.5.0 — 2026-10-14

Needs CLI v0.13.0 for the remote session indicators and packages v52 for
the remote Claude to-do. With older ones, sessions are listed as before,
without indicators.

### Added

- Each session in the sidebar shows its git branch (or folder) under its
  name and how long it has run. A remote session shows a spinner while
  its coding agent works, and an orange dot when the agent rings the
  terminal bell to ask for you. Settings → Coding agents → Sidebar turns
  each one on or off. See
  [session indicators](how-it-works/session-indicators.md).
- Auto-connect on startup, off by default: Settings → Workspaces → Edit →
  App settings. When on, the app connects that workspace's sessions in
  the background as it starts, three at a time, so they open at once.

### Changed

- Every workspace's session list refreshes every 5 seconds through one
  `devmachine sessions` call, not only the selected workspace.
- Names now match across the app and these docs: the session grid (was
  "Workspace home"), the context panel, coding agents (was "harnesses"),
  End session (was "Delete") and Published apps (was "Subdomains").

### Fixed

- A Claude session's To-do shows the session's own tasks. It no longer
  shows the checklist of a plan file the session happened to edit.
- The sidebar's + menu lists only the workspaces shown in the sidebar.

## v0.13.0 — 2026-10-09

### Added

- `devmachine sessions` lists every workspace's tmux sessions with their
  folder, git branch, age, coding agents, and whether each is busy or
  asks for attention. All workspaces are asked at once; one that cannot
  answer carries its own error and the others still answer. See
  [sessions](reference/commands.md#sessions).

## App v0.4.0 — 2026-10-09

Shows download progress with CLI v0.12.0. With an older CLI, downloads
work as before, without the progress bar.

### Added

- Downloading from the Files tab, or dragging a file to Finder, shows a
  card with the download's progress until the "Saved to" or error notice
  takes its place. A folder has no size until its archive ends, so its
  card says how much has arrived instead.

## v0.12.0 — 2026-10-09

### Added

- `download --progress` writes the bytes received so far to stderr, one
  JSON line at a time: `{"remote": "...", "done": N, "total": N}`. Every
  path is sized before the first byte moves, so the first lines carry
  each total. A folder's `total` is 0. See
  [download](reference/commands.md#download).

## App v0.3.0 — 2026-10-09

Needs CLI v0.11.0 and packages v49. With an older CLI or packages, a banner
in the corner says what to update.

### Added

- Share a session. Right-click a workspace session and choose Share…: pick a
  name, how long (15 minutes to 8 hours) and whether guests only watch or
  can type. The app publishes the workspace's share server at
  `share-<workspace>.<your domain>` the first time, so the link works for
  anyone; the password shows once, beside it. Needs the `session-share`
  package on the workspace. See [Share a session](guides/share-a-session.md).
- A shared session has a mark beside its name in the sidebar, orange when
  guests can type. Its menu has Open chat, Copy share link, Add 30 minutes
  and Stop sharing.
- Chat with the people watching. A Chat tab in the context panel shows what
  guests write on the shared page, and you answer there; new messages show
  as a count on the session's mark.
- Settings → Shares lists every session this Mac shared, with Stop and Copy
  link for the ones still open.
- ⌘K: "Share <session>…".
- Widgets can be as tall as what they show (engine 1.7): on Home, a widget
  set to auto height follows its content.

### Fixed

- Home widgets keep their place, in proportion, when the sidebar hides.
- A sidebar row that fits its height no longer widens the panel on every
  pass and hangs the app.
- A widget card in a sidebar keeps the inset of its title instead of
  touching the edges.
- Durations and list errors in a board read exactly as the CLI reads them.

## v0.11.0 — 2026-10-08

### Added

- Widget engine 1.7: a widget can be as tall as what it shows. On Home,
  `size: auto` keeps the frame to `{x, y, w}` and the height follows the
  content; a set height is a cap. `widgets add` gives a growing widget
  `size: auto` on Home. See [the widget format](reference/widget-format.md).
- A guide to [sharing a session](guides/share-a-session.md) with the
  `session-share` package: someone watches, or types into, one of your
  tmux sessions for a limited time, in a browser or over SSH.

## v0.10.1 — 2026-10-08

### Fixed

- A dry run (`sync --check`) that installs skills no longer fails with
  `getgrnam(): name not found` on machines with an older Ansible, such as
  the one Ubuntu 24.04 ships. A real sync was not affected.
- Only one sync runs on a machine at a time. A second one, from another
  terminal or the app's Prepare button, used to delete the first one's
  files halfway through. It now stops at once with "another sync is
  running on …". See [One sync per machine](how-it-works/one-sync-per-machine.md).
- `packages validate` warns when one of your packages reads
  `devmachine_account` without setting it first. Such a package can pick
  up another workspace's account on a machine with several workspaces.
  The warning says which task to add.

## App v0.2.0 — 2026-10-07

Needs CLI v0.10.0 and packages v41. With an older CLI or packages, a banner
in the corner says what to update.

### Added

- Widgets on Home, the sidebar, a session's context sidebar and the menu bar.
  Home is a canvas you drag and resize widgets on; the sidebars are stacks
  you reorder; the menu bar title shows one widget and the popover shows
  the rest as tabs. See [Widgets](concepts/widgets.md).
- A gallery lists the widgets you can add. "New widget" makes one from five
  templates: a command, a URL, a web page, a coding harness's answer to a
  prompt, or a session's screen.
- Each widget's menu has Edit…, to change its title, inputs and refresh
  time, and Choose…, to pick the machines, workspaces or harnesses it shows.
- A widget that runs code it did not ship with asks before it runs, and
  asks again when what it runs changes.
- The pull requests panel is a widget on Home and in both sidebars.
- A prompt widget can pick its harness's permission mode. A mode that runs
  without checks shows a red warning and runs only when you press refresh.
- Settings can reset Home, each sidebar and the menu bar to their default
  widgets.

### Changed

- The default Home shows what Home showed before, as widgets: the clock,
  the summary, every machine in a row and one usage card per harness, laid
  out for the window's size.
- Delete and Remove in the sidebar now ask with the same End session dialog
  as ⌘W.
- One workspace whose login is refused no longer pauses every workspace.
  Only that workspace stops, or its machine when the machine doesn't answer
  or several of its logins are refused. The sidebar says so under the
  workspace, with Try again.

### Fixed

- A deleted, renamed or new session shows in the sidebar at once, and a
  late list can no longer bring a deleted session back.
- Deleting a session that tmux had already closed no longer shows an error.

## v0.10.0 — 2026-10-07

### Added

- Widgets for the macOS app (engine 1.6). A board lists the widgets for one
  place: Home, the sidebar, a session's context sidebar, the menu bar title
  and the menu bar popover. See [Widgets](concepts/widgets.md) and [the
  widget format](reference/widget-format.md).
- `widgets list`, `schema`, `validate`, `add`, `move`, `remove` and `set`
  read and change boards. Each one answers in JSON with `--format json`.
  `widgets list --board` shows only the widgets that fit that place.
- A package can ship widgets in its `widgets` folder, and declare
  `providers`: commands its widgets may read on a machine or workspace.
- A widget can be written straight into a board, without a package. Its
  source is a command, a web address, a coding harness's answer to a
  prompt, or a session's screen.
- A widget input can be a choice of machines, workspaces or harnesses, one
  or many. A board fills it with a name or a list.
- A board entry can override its widget's `title` and `every`. `widgets set`
  changes them, and an empty value puts the widget's own back.
- A prompt widget takes `permission_mode`, with the names Claude and Codex
  use. A mode that runs without checks only runs when you press refresh
  (`every: manual`). See [A prompt widget's permission
  mode](how-it-works/a-prompt-widgets-permission-mode.md).
- `packages install <git-address>` fetches a package from git, shows what
  it brings and asks before it writes it. `packages update` fetches it
  again and says what changed; `packages remove` deletes it.
- `run --argv` runs a program with its words exactly as given, `run
  --package --script` runs one file of an installed package, and
  `--no-log` keeps a run out of the log.

### Changed

- `run` exits with the command's own exit code, 255 when it never ran, and
  stops when it gets SIGTERM.
- Over SSH, `run --argv` and `run --package` send the command on standard
  input to `/bin/sh`, so a fish login shell never reads it.

### Fixed

- `run` no longer adds its own error line under a command's own failure.
- When SSH tries a machine's addresses, it moves to the next one only when
  the first never connected.

## v0.9.0 — 2026-10-07

### Added

- A package variable can declare its `type`: `string`, `boolean`, `number`,
  `list` or `map`, and a list of mappings names its entries' fields with
  `items.fields`. See [Types](reference/package-format.md#types).
- `workspaces edit` and `machines edit` refuse a `--set` that does not fit
  its variable's type, and `sync` refuses such a setting before it reaches
  the machine. The error names the setting and the entry, such as
  `workspace.repos[0]: "url" is required`.
- `packages validate` refuses a default that does not fit its own type.
- A guide for an old Mac as a machine.

### Changed

- `packages list` reports a variable's declared type, and the settings
  reference names the fields a list's entries take.
- Getting started no longer assumes a VPS: a Linux box or a Mac you already
  have works too.

## App v0.1.22 — 2026-10-07

### Added

- Adding a machine asks what happens to SSH password login once the key
  works: off for every account, off except the accounts you pick, or left
  as it is.
- Settings → Machines → ⋯ → SSH password login shows which accounts can
  still log in with a password, and changes it.

### Changed

- A new workspace on a machine that has never synced shows one card that
  asks for the first sync, instead of two cards.
- The app calls a workspace an account on its machine, not a Linux account,
  and picks the packages that fit a machine by its real system.

## v0.8.2 — 2026-10-07

### Added

- `setup` and `machines add` ask before they turn SSH password login off,
  and can keep it for the accounts you name. `--keep-password-login a,b`
  answers without a terminal.
- `machines password-login <machine>` shows which accounts can log in with
  a password, and changes it later with `--off`, `--keep a,b` or `--on`.
  See [Password login](how-it-works/password-login.md).
- `machines list`, `machines show` and `config show` report each machine's
  known system as `platform` in JSON.
- With packages v39, `docker` (colima, one VM per workspace), `tailscale`,
  `claude-remote-control`, `caddy`, `firewall`, `ssh_hardening` and
  `hostinger` run on a Mac too.

### Fixed

- `workspaces new` leaves out a package the machine's system cannot run,
  and says so. `packages add` and `workspaces edit --add` refuse one before
  anything is written, instead of failing later in `sync`.
- `expose`, `login` and the Caddy reload in `sync` find tools that Homebrew
  or MacPorts installed on a Mac, and `login tailscale` finds the CLI inside
  the Tailscale app.

## v0.8.1 — 2026-10-06

### Added

- A distribution based on Debian, Ubuntu or Arch Linux is set up the way
  its base is: Linux Mint and Pop!_OS like Ubuntu, Manjaro, EndeavourOS and
  CachyOS like Arch. `setup` says it is not tested, and `doctor` shows it as
  a warning. Fedora, Rocky Linux, openSUSE and Alpine are still refused.
- The [Supported systems](supported-systems.md) page lists every system a
  machine can run and what works on each.

### Fixed

- Sharing a login into a workspace works on a Mac, which has no `runuser`.
- `stats` reads a Mac machine instead of failing.
- `setup` and `machines add --tailscale` no longer give a Mac the Linux-only
  `tailscale` package.
- The hint to remove an old site by hand reloads Caddy on a Mac too.

## v0.8.0 — 2026-10-06

### Added

- Machines can run Arch Linux or macOS, not only Debian and Ubuntu. `setup`
  and `machines add` read the system first and refuse one they do not know,
  before changing anything.
- On Arch, Ansible comes from `pacman` without a partial upgrade.
- On a Mac, the `mac-brew` or `mac-ports` package prepares the machine: the
  Command Line Tools, the package manager and Ansible. `--package-manager
  brew|ports` picks one when the Mac has neither or both, and
  `--install-prerequisites` agrees to install what is missing. `--yes` never
  installs them.
- A new Mac starts with `base` and `devmachine-app`; `essentials` is
  Linux-only.
- `machines show` prints a machine and what the CLI last observed about it:
  system, package manager, init system, where Ansible lives.
- `run` puts a Mac's package manager on `PATH`, and shows the remote
  command's errors on stderr.
- `doctor` checks a Mac's prerequisites, and warns when a Mac's Remote Login
  leaves a workspace account out; `devmachine sync` adds the account.
- `machines create-local --distro arch` makes an Arch Linux VM for testing.
- `--fingerprint` and `machines trust --expect` accept the fingerprint of any
  of the host's key types, not only the one the CLI negotiates.

### Changed

- After turning password login off, `setup` checks with `sshd -T` that it
  really is off, and takes its change back if sshd ignores it.
- `sync` refuses, before changing the machine, a package whose `platforms`
  leaves the machine's system out.
- A workspace package for macOS alone is now accepted.
- `machines rm` also forgets what the CLI observed about the machine.
- A package directory that is a symlink is followed when it is sent to the
  machine.

## App v0.1.21 — 2026-10-06

### Added

- With harness icons on, a session that runs no coding agent shows a
  terminal icon before its name, the same size as the agent icons.
- A session running [Herdr](https://herdr.dev/) shows the Herdr icon.

## App v0.1.20 — 2026-10-06

### Changed

- The Operator session asks which coding agent to start every time it
  starts, not only the first time. Your last pick is selected, so starting
  it again is one click. Only the first pick asks the agent what you can do
  here.

## v0.7.32 — 2026-10-06

### Fixed

- Two commands that download the same packages release at once no longer
  delete each other's copy. `update` could fail on its skills step with
  `package release v34 has no package named "devmachine-skills"` while the
  Mac app listed packages at the same moment.

## App v0.1.19 — 2026-10-05

### Added

- The Operator session, the first time you open it, asks which coding agent
  on your Mac to start in it, or a plain terminal.
- Settings → General → Enable Operator session hides the Operator without
  ending its shell.
- A newer packages release gets its own update card. Updating moves the
  packages pin and your skills, and never touches a machine.

### Fixed

- A packages update whose CLI reports nothing now shows as failed, not done.

## App v0.1.18 — 2026-10-05

### Added

- Drag the sidebar into your own order. A workspace's header moves the whole
  workspace, Local included; a session moves only inside its own workspace.
  The order survives a relaunch, and hiding a workspace forgets its place.

## v0.7.31 — 2026-10-05

### Added

- `update --no-machines` brings the CLI, the packages pin and the skills up
  to date and stops there: no doctor, no sync, no question. `--format json`
  reports each step.
- `packages outdated` says which packages release you pin and whether a
  newer one is out.
- A short hint, at most once a day and on the first run of a new CLI
  version, when a newer packages release is out: `run devmachine update`.
  `DEVMACHINE_NO_UPDATE_HINT=1` turns it off.

## v0.7.30 — 2026-10-05

### Added

- Each machine has a location — where it is, such as `hostinger`, `home`
  or `local`. Set it with `--location` on `machines add`, `machines
  create-local` and `machines edit`; `machines add` asks for it, with
  `external` as the default. `machines list` shows a LOCATION column, and
  the JSON output reports it for every machine.

## v0.7.29 — 2026-10-03

### Added

- `--format json` prints workspace defaults, each package's variables and
  each workspace's login sharing.
- `packages list --format json` says whether each declared login can be
  shared from the machine.

## v0.7.28 — 2026-10-03

### Added

- Skills for the Antigravity, Kimi and Cline agents, linked where each agent
  looks for them, on your computer and in workspaces.
- `machines create-local` takes `--cpus`, `--memory` and `--disk`, checks
  them against this computer and reports them in its output.

### Fixed

- `run` names its SSH control sockets with a short hash, and falls back to
  `/tmp/dm-<uid>`, so a long home path fits the socket length limit.

## v0.7.27 — 2026-10-02

### Added

- `machines add` works without a terminal:
  - `--password-stdin` installs the key on a server that only takes a
    password.
  - `--key agent:<fingerprint>` uses a key the SSH agent holds.
  - `--address` with no `config.yml` writes the configuration `setup` would
    write.
- `machines scan` reports the SSH host key of an address you have not added,
  and writes nothing.
- `machines create-local --add` creates the VM and adds it in one step.
- `machines edit` sets and unsets a machine's package settings;
  `workspaces edit` takes `--unset`.
- `machines list --format json` reports each machine's packages.
- `packages list --format json` reports each package's kind, category,
  platforms, needs and declared credentials.
- A package manifest can declare the platforms it runs on.
- `expose rm` asks before it removes a DNS record. `--keep-dns`, on
  `expose rm` and `workspaces destroy`, leaves the record.

### Fixed

- `expose rm` removes the A record `expose add` made, and leaves a name that
  now points somewhere else alone. A record it could not remove shows in
  `dns_error`.
- `expose rm --no-apply` prints a `dns rm` that names the serving machine.
- `workspaces destroy` removes its sites' DNS records, like `expose rm`.
- `machines list`, `config show` and `packages list` answer when there is no
  `config.yml`, instead of failing.
- `machines add` writes the machine, and the host key, only after the key
  works. A failed run can simply run again.
- `machines add` with questions and no `config.yml` sends you to `setup`,
  which also asks for the domain.
- Every command that writes `config.yml` holds a file lock for the whole
  change, so two edits at once no longer lose one.
- Removing several sites asks each DNS provider and lists each zone once.

## v0.7.26 — 2026-10-02

### Fixed

- `credentials push` replaces a rotated value.
- `expose add` still publishes the site when the DNS provider refuses the
  record, and says the record was not written.
- Rotation touches only the env files the CLI owns, and never follows a link.

## v0.7.25 — 2026-10-02

### Added

- `expose add --via` publishes a workspace through another machine's Caddy.

### Fixed

- `expose` points the name at the machine's first public address, not at a
  private one listed first.
- `expose` refuses a removal that would leave a site served elsewhere without
  its route.

## v0.7.24 — 2026-10-01

### Added

- `machines add` adds a machine in one command, with no questions, given
  `--name`, `--address` and `--fingerprint`.
- `machines trust --check` reports a changed host key, and `--expect` pins the
  new one.

### Fixed

- System steps run through `sudo -n` when the admin login is not root.
- The key is installed when Tailscale SSH let the connection in.
- `sshd -t` works on a server whose socket-activated sshd never made
  `/run/sshd`.
- A failed remote command carries its stderr into the error, so a refusal
  says why.
- SSH aliases live in one file, recorded as `ssh_aliases_path`.
- `sync --tags` locks only the packages that ran.

## v0.7.23 — 2026-10-01

### Added

- `download` brings files and folders from a workspace to this computer. It
  never overwrites a file, and sends a folder as one `tar.gz`.
- `update --cli-only` replaces only the CLI binary.

### Fixed

- `upload` and `download` match a file name a Mac sends in decomposed form
  (NFD) to the name on the machine.

## v0.7.22 — 2026-10-01

### Added

- `doctor` without `--machine` checks every configured machine, one block
  each, and fails only when one fails.

### Fixed

- `doctor` skips the SSH aliases check when `ssh_aliases` is off.

## v0.7.21 — 2026-10-01

### Added

- `expose add` and `expose rm` apply the workspace's routes to Caddy at once,
  checked first, instead of waiting for the next `sync`.

## v0.7.20 — 2026-09-30

### Added

- Private networks are resolved, joined and aliased through the package that
  declares their prefix.

### Changed

- `doctor` warns about missing credentials, and fails only when a machine
  cannot be used.

## v0.7.19 — 2026-09-30

### Added

- `update` updates the CLI, the packages pin and the skills in one command,
  then checks your machines before any sync.

## v0.7.18 — 2026-09-30

### Added

- `upload` sends local files into a workspace's or a machine's home.
- A workspace's own app secrets, delivered as dotenv files.
- `doctor` checks SSH aliases by resolving them with `ssh -G`.

### Fixed

- Secrets and credentials refuse a path that leaves the workspace home
  through a symlink.
- A secret that moved to another env file leaves the old one on the next
  push.
- `login tailscale` prints the hosts block to paste when it cannot read the
  tailnet name.
- A command's input is never sent again, in part, to another address.

## v0.7.17 — 2026-09-29

### Added

- `setup` and `machines add` ask about SSH aliases and Tailscale.
- The CLI keeps SSH aliases up to date after workspace changes and `sync`.
- `login tailscale` adds the machine's tailnet name to `config.yml`.
- `doctor` warns when the SSH aliases block is missing or out of date.

## v0.7.16 — 2026-09-29

### Added

- `setup` writes an `AGENTS.md` into a new configuration.

## v0.7.15 — 2026-09-29

### Fixed

- `setup` remembers the agent key you chose, not every key the agent holds.

## v0.7.14 — 2026-09-29

### Added

- New machines start with the `essentials` package. `setup --no-essentials`
  starts bare.
- Every workspace gets the `workspace` package first, and it cannot be
  removed.
- Packages have a `category` field.

## v0.7.13 — 2026-09-29

### Fixed

- `sync` reloads Caddy when a site file changes.
- `run` says why the server refused the key, instead of trying the next
  address.

## v0.7.12 — 2026-09-28

### Fixed

- A local command that fails says why.

## v0.7.8 to v0.7.11 — 2026-09-28

No change to the CLI. These releases carry a plainer manual, the new GitHub
organisation `mydevmachine`, and the site at mydevmachine.sh.

## v0.7.7 — 2026-09-28

### Added

- Skills install right after `brew install`, before `setup`.

### Fixed

- `setup` pins the latest packages release.

## v0.7.6 — 2026-09-28

### Fixed

- `sync` removes what a package left behind when the package leaves the plan.

## v0.7.5 — 2026-09-28

### Changed

- `run` reuses one SSH connection across runs, so it is faster.

## v0.7.4 — 2026-09-28

### Fixed

- SSH aliases get the `-pub` fallback when the first address is literal.

## v0.7.3 — 2026-09-28

### Fixed

- Every `sync` starts from an empty bundle.

## v0.7.2 — 2026-09-28

### Fixed

- Answers go to stdout, where a program reads them.

## v0.7.1 — 2026-09-28

### Fixed

- This computer is never the machine a command picks on its own.
- A package needs no credential to be run.

## v0.7.0 — 2026-09-26

### Added

- `skills`: install and manage agent skills on this computer, and keep them
  in sync in workspaces.
- `workspaces edit` changes the default packages for future workspaces.
- `expose` keeps a workspace's published routes in the configuration, and
  `sync` writes them into Caddy.
- `expose list` reads the configuration and the machine.
- `workspaces destroy` deletes the account, its home and its configuration.
- A `self` machine is this computer, set up without SSH. `machines list`
  says which machine is this computer.
- `run` reaches a package's entrypoint as a workspace's account.

### Fixed

- `expose list` and `expose rm` work when Caddy is gone from the machine.
- `workspaces destroy` refuses when a route's file cannot be found.

## v0.6.3 — 2026-09-24

### Fixed

- `setup` resumes a machine it started to prepare.

## v0.6.2 — 2026-09-23

### Fixed

- A local recipe overrides a released package.

## v0.6.1 — 2026-09-23

### Added

- Host-key trust: the CLI checks the server's identity on every connection,
  interactive or not, from a trust store kept with your configuration.
- `setup` trusts the host before it logs in.
- `machines` can trust and rotate a host key on request.
- `doctor` reports SSH host trust before it connects.

### Fixed

- `setup --yes` never publishes anything; publishing without a terminal needs
  explicit consent.

## v0.6.0 — 2026-09-22

### Added

- Your configuration can be a git repository. `setup` writes the ignore file
  first, and every change is committed, but never a path that holds a
  secret.
- `secrets` lists what a machine needs, with no values.
- `expose add`, `expose list` and `expose rm` publish a site through Caddy,
  and point the hostname at the machine first.
- `tunnel` reaches a remote port privately over `ssh -L`.
- `machine` checks and sets up your own computer.

### Fixed

- A tunnel ends with the command.
- Whether a commit is signed follows your git configuration.

## v0.5.0 — 2026-09-22

### Added

- DNS: `dns providers`, `dns list`, `dns check`, `dns add` and `dns rm`. The
  CLI asks the installed providers which one holds the zone.
- `run --package` reaches a package, and asks it what it accepts.
- `packages` can generate a DNS provider that already meets the contract.
- `doctor` reports each DNS provider and the zones it holds.

### Fixed

- A package that reads a shared login picks it up in the same `sync`.
- `login` reaches a machine the CLI just made.

## v0.4.0 — 2026-09-21

### Added

- Workspaces, each with SSH aliases to reach it.
- Package variables, set per machine or workspace, or on the command line.
- `credentials`: list what a machine is missing and the command that fixes
  each one, then push values without them ever reaching a command argument.
- `login` runs a package's own login where it has to happen.
- Shared logins: one sign-in copied into several workspaces, with a way for
  a workspace to keep its own.
- `doctor` checks every declared credential.

## v0.3.0 — 2026-09-19

### Added

- `setup` finds out whether a key already works, falls back to a password,
  installs a key, proves it, then turns password login off.
- Keys: a dedicated key the CLI makes, or one the SSH agent holds.
- `setup` installs Ansible.
- `machines create-local` makes a machine on this computer.
- `machines add` adds a second machine; `machines rm` forgets one without
  touching it.

## v0.2.0 — 2026-09-19

### Added

- Packages: read and check `package.yml`, fetch a pinned release and verify
  its checksum, let a local recipe override a published one.
- `packages` lists what exists, and puts a package on a machine or a
  workspace.
- `sync` shows a plan, then applies the packages with Ansible on the
  machine.
- A history of every command that touched a machine.
- Writing the configuration back keeps your comments.

## v0.1.0 — 2026-09-18

First release.

- `setup` writes the configuration through a wizard.
- Machines and workspaces in the configuration; `machines list`.
- `doctor`, `stats`, `ssh`, `mosh` and `run`.
- Addresses with fallback, over SSH.
- Provider tokens in the OS keychain, with a file fallback.
- DNS provider interface, and a check of a name from outside.
- `help` prints the command surface as JSON.
