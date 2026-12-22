#!/usr/bin/env bash
# The private layer and the delegates on the hubs, for real: two hubs on one disposable VM, each
# with its own clone of a git repository that also lives there, a computer
# that splits the configuration, and a second computer that joins. Nothing
# here touches the configuration, device key or hubs of the computer running
# it.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
source "$ROOT/scripts/accept/common.sh"
accept_reset

if [ -z "${ACCEPT_RUN_DIR:-}" ]; then
  make_run_dir >/dev/null
  ACCEPT_OWNS_RUN_DIR=1
else
  ACCEPT_OWNS_RUN_DIR=0
fi

VM="devmachine-accept-${ACCEPT_RUN_ID:?ACCEPT_RUN_ID is required}-layer"
require_accept_vm "$VM" || exit 1

SCENARIO_DIR=$(mktemp -d "$ACCEPT_RUN_DIR/private-layer.XXXXXX")
DEVMACHINE_CONFIG=$(mktemp -d "$SCENARIO_DIR/config.XXXXXX")
SCENARIO_LOG_DIR="$SCENARIO_DIR/logs"
DEVMACHINE_STATE="$SCENARIO_DIR/device"
XDG_STATE_HOME="$SCENARIO_DIR/state"
DESK_CONFIG="$SCENARIO_DIR/desktop-config"
DESK_STATE="$SCENARIO_DIR/desktop"
mkdir -p "$SCENARIO_LOG_DIR" "$DEVMACHINE_STATE" "$XDG_STATE_HOME" "$DESK_STATE"
export DEVMACHINE_CONFIG DEVMACHINE_STATE XDG_STATE_HOME
# The commits here are the scenario's own, whatever this computer's git says.
export GIT_CONFIG_GLOBAL="$SCENARIO_DIR/gitconfig" GIT_CONFIG_NOSYSTEM=1
printf '[user]\n\tname = operator\n\temail = operator@example.com\n[init]\n\tdefaultBranch = main\n' >"$GIT_CONFIG_GLOBAL"

cleanup_layer() {
  if [ -d "$SCENARIO_DIR/operator-keys" ] && [ ! -e "$DEVMACHINE_CONFIG/keys" ]; then
    mv "$SCENARIO_DIR/operator-keys" "$DEVMACHINE_CONFIG/keys"
  fi
  destroy_accept_vm "$VM" || echo "could not delete $VM: remove it with limactl delete -f $VM" >&2
  if [ "${KEEP_ACCEPT_VM:-0}" = 1 ]; then
    printf 'keeping %s\n' "$SCENARIO_DIR" >&2
    return
  fi
  rm -rf "$SCENARIO_DIR"
  if [ "$ACCEPT_OWNS_RUN_DIR" -eq 1 ]; then
    rm -rf "$ACCEPT_RUN_DIR"
  fi
}
trap cleanup_layer EXIT
trap 'cleanup_layer; exit 130' INT TERM

die() {
  echo "$1" >&2
  last=$(ls -t "$SCENARIO_LOG_DIR"/*.log 2>/dev/null | head -1)
  [ -n "$last" ] && { echo "--- last lines of $(basename "$last")" >&2; tail -40 "$last" >&2; }
  on_vm "journalctl -u devmachine-hub1 -u devmachine-hub2 --no-pager -n 30" >&2 || true
  exit 1
}
[ -x "${DEVMACHINE_ACCEPT_BIN:-}" ] || die "DEVMACHINE_ACCEPT_BIN must name the local acceptance CLI"
[ -d "${PACKAGES:-}/packages/workspace" ] || die "PACKAGES must name a packages checkout with the workspace package"

case "$(uname -m)" in
  arm64 | aarch64) ARCH=arm64 ;;
  x86_64 | amd64) ARCH=amd64 ;;
  *) die "no Linux build for $(uname -m)" ;;
esac
# The last release whose hubs do not hold the private layer.
OLD_VERSION=0.26.0
DM="$DEVMACHINE_ACCEPT_BIN"
(cd "$ROOT" && GOOS=linux GOARCH=$ARCH CGO_ENABLED=0 go build -o "$SCENARIO_DIR/new-linux" ./cmd/devmachine) \
  >"$SCENARIO_LOG_DIR/build.log" 2>&1 || die "could not build the CLI for Linux"
mkdir -p "$SCENARIO_DIR/old"
curl -fsSL "https://github.com/mydevmachine/devmachine/releases/download/v$OLD_VERSION/devmachine_${OLD_VERSION}_linux_$ARCH.tar.gz" \
  | tar -xzf - -C "$SCENARIO_DIR/old" devmachine || die "could not download v$OLD_VERSION"
# The last release whose private layer holds no package settings, for this
# computer.
SETTINGS_OLD_VERSION=0.27.1
mkdir -p "$SCENARIO_DIR/before-settings"
curl -fsSL "https://github.com/mydevmachine/devmachine/releases/download/v$SETTINGS_OLD_VERSION/devmachine_${SETTINGS_OLD_VERSION}_$(uname -s | tr '[:upper:]' '[:lower:]')_$ARCH.tar.gz" \
  | tar -xzf - -C "$SCENARIO_DIR/before-settings" devmachine || die "could not download v$SETTINGS_OLD_VERSION"

on_vm() {
  limactl shell --workdir / "$VM" -- sudo sh -c "$1" 2>&1
}
desktop() {
  DEVMACHINE_CONFIG="$DESK_CONFIG" DEVMACHINE_STATE="$DESK_STATE" "$DM" "$@"
}
wait_for() {
  what=$1
  shift
  for _ in $(seq 1 60); do
    if "$@" >/dev/null 2>&1; then return 0; fi
    sleep 1
  done
  die "timed out waiting for $what"
}
check() {
  name=$1
  shift
  if "$@" </dev/null >>"$SCENARIO_LOG_DIR/checks.log" 2>&1; then pass "$name"; else fail "$name"; tail -5 "$SCENARIO_LOG_DIR/checks.log"; fi
}
refused() {
  name=$1
  want=$2
  shift 2
  if out=$("$@" 2>&1); then
    fail "$name"
    show_got "$out"
    return
  fi
  contains "$out" "$want" "$name" || true
}

# ---- a machine, a workspace and a repository ----------------------------

accept_create_local "$VM" >"$SCENARIO_LOG_DIR/create.log" 2>&1 || die "could not create $VM"
CLOUD_INIT=$(limactl shell "$VM" -- cloud-init status --wait 2>&1 || true)
case "$CLOUD_INIT" in
  *"status: done"*) ;;
  *) die "$VM did not finish cloud-init: $CLOUD_INIT" ;;
esac
on_vm "systemctl stop unattended-upgrades apt-daily.timer apt-daily-upgrade.timer; systemctl kill unattended-upgrades" \
  >/dev/null 2>&1 || true
PORT=$(limactl list --format '{{.SSHLocalPort}}' "$VM")
[ -n "$PORT" ] || die "$VM never received an SSH port"
printf '%s\n' "$VM" "127.0.0.1" "root" "$PORT" "example.com" "y" "1" "devmachine" \
  | "$DM" setup --no-essentials --no-aliases >"$SCENARIO_LOG_DIR/setup.log" 2>&1 || die "could not set up $VM"
mkdir -p "$DEVMACHINE_CONFIG/packages"
cp -R "$PACKAGES/packages/workspace" "$DEVMACHINE_CONFIG/packages/"
for ws in alice bob carol; do
  "$DM" workspaces new "$ws" --packages workspace --yes >>"$SCENARIO_LOG_DIR/ws.log" 2>&1 || die "could not add $ws"
done
"$DM" sync --yes >"$SCENARIO_LOG_DIR/sync.log" 2>&1 || die "could not sync $VM"
"$DM" device name operator >/dev/null 2>&1 && "$DM" auth join >"$SCENARIO_LOG_DIR/join.log" 2>&1 || die "could not trust this device"
desktop device name desktop >/dev/null 2>&1 || die "could not name the second computer"
"$DM" auth add desktop --key "$(desktop --format json device show | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])')" \
  >>"$SCENARIO_LOG_DIR/join.log" 2>&1 || die "could not trust the second computer"

free_port() {
  while :; do
    p=$((20000 + RANDOM % 20000))
    curl -s -o /dev/null --max-time 1 "http://127.0.0.1:$p/" || break
  done
  echo "$p"
}
P1=$(free_port)
P2=$(free_port)
on_vm "command -v git >/dev/null || (apt-get update -qq && apt-get install -y -qq git)" >"$SCENARIO_LOG_DIR/git.log" || die "no git on $VM"
limactl copy "$SCENARIO_DIR/new-linux" "$VM:/tmp/new" >/dev/null 2>&1 && limactl copy "$SCENARIO_DIR/old/devmachine" "$VM:/tmp/old" >/dev/null 2>&1 \
  || die "could not copy the CLIs"
on_vm "set -e; mkdir -p /usr/local/libexec/devmachine; install -m 0755 /tmp/new /usr/local/libexec/devmachine/new; \
  install -m 0755 /tmp/old /usr/local/libexec/devmachine/old; git init -q --bare -b main /srv/config.git; \
  ssh-keygen -q -t ed25519 -N '' -f /root/.ssh/hub_reaches_machine; cat /root/.ssh/hub_reaches_machine.pub >> /root/.ssh/authorized_keys" \
  >"$SCENARIO_LOG_DIR/vm.log" || die "could not prepare $VM"

{
  printf 'format: 1\nhubs:\n'
  for n in 1 2; do
    port=$P1; [ "$n" = 2 ] && port=$P2
    key=$(on_vm "mkdir -p /var/lib/hub$n; chmod 700 /var/lib/hub$n; export DEVMACHINE_STATE=/var/lib/hub$n; cd /; \
      /usr/local/libexec/devmachine/new device name hub$n >/dev/null; /usr/local/libexec/devmachine/new --format json device show" \
      | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])')
    printf '  - name: hub%s\n    address: http://127.0.0.1:%s\n    key: %s\n    since: 2026-12-18T00:00:00Z\n' "$n" "$port" "$key"
  done
} >"$DEVMACHINE_CONFIG/hub.yml"

export GIT_SSH_COMMAND="ssh -i \"$HOME/.lima/_config/user\" -p $PORT -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR"
VM_USER=$(limactl shell --workdir / "$VM" -- id -un)
on_vm "chown -R $VM_USER /srv/config.git; git config --system --add safe.directory '*'" >/dev/null
# What `devmachine setup git` leaves, with the repository on the VM.
cat >"$DEVMACHINE_CONFIG/.gitignore" <<'EOF'
keys/
secrets.json
cache/
history.log
*.env
state/
chats/
logs/
EOF
git -C "$DEVMACHINE_CONFIG" init -q && git -C "$DEVMACHINE_CONFIG" add -A && git -C "$DEVMACHINE_CONFIG" commit -q -m "chore: start" \
  && git -C "$DEVMACHINE_CONFIG" remote add origin "ssh://$VM_USER@127.0.0.1/srv/config.git" \
  && git -C "$DEVMACHINE_CONFIG" push -q -u origin main >"$SCENARIO_LOG_DIR/push.log" 2>&1 || die "could not push the configuration"

# start_hub n binary: the way `hub deploy` runs one, minus the tailnet.
start_hub() {
  port=$P1; [ "$1" = 2 ] && port=$P2
  on_vm "set -e; d=/var/lib/hub$1; [ -d \$d/config ] || git clone -q /srv/config.git \$d/config; \
    systemctl stop devmachine-hub$1 2>/dev/null || true; systemctl reset-failed devmachine-hub$1 2>/dev/null || true; sleep 4; \
    systemd-run -q --unit devmachine-hub$1 -p Restart=always -p Environment=HOME=/root -p Environment=DEVMACHINE_STATE=\$d -p Environment=DEVMACHINE_CONFIG=\$d/config \
      /usr/local/libexec/devmachine/$2 hub serve --listen 127.0.0.1:\$(( $port )) --git-sync 2s" >>"$SCENARIO_LOG_DIR/hubs.log"
}
answers() { "$DM" hub get --hub "http://127.0.0.1:$1" /v1/health; }
start_hub 1 new && start_hub 2 old || die "could not start the hubs"
wait_for "hub1" answers "$P1"
wait_for "hub2" answers "$P2"

# ---- a delegate -------------------------------------------------------------

in_alice() { on_vm "sudo -iu alice /usr/local/libexec/devmachine/devmachine delegate $1"; }
"$DM" sentinel deploy "$VM" --binary "$SCENARIO_DIR/new-linux" >"$SCENARIO_LOG_DIR/sentinel.log" 2>&1 || die "could not deploy the sentinel"
"$DM" hub sync >/dev/null 2>&1
sentinel_online() { "$DM" hub get --hub "http://127.0.0.1:$P1" /v1/machines | grep -q '"online":true'; }
wait_for "the sentinel" sentinel_online
refused "a workspace that is no delegate is told so" "not a delegate" in_alice list
DELEGATED=$("$DM" workspaces delegate alice --to bob --can sessions --yes 2>&1)
printf '%s\n' "$DELEGATED" >"$SCENARIO_LOG_DIR/delegate.log"
contains "$DELEGATED" "Left out: hub2: is too old for delegates" "a hub from before delegates is named and left out" || true
contains "$DELEGATED" "alice works in bob now" "a workspace is made a delegate" || true
OLD_HUB=$(on_vm "sudo -iu alice env DEVMACHINE_CONFIG=/tmp/none /usr/local/libexec/devmachine/devmachine hub get --hub http://127.0.0.1:$P2 /v1/workspaces")
contains "$OLD_HUB" "401" "the old hub gives the delegate nothing" || true
contains "$(in_alice list)" "bob" "the delegate lists the workspace it was given" || true
refutes "$(in_alice list)" "carol" "and not the others" || true
check "it starts a session there" in_alice "new bob work"
check "it types into it" in_alice "send bob work 'echo sum-\$((40+2))'"
shows_sum() { in_alice "screen bob work" | grep -q sum-42; }
wait_for "the session to answer the delegate" shows_sum
pass "it reads what the session shows"
refused "a level below run runs no command" "may only sessions in bob" in_alice "run bob id"
check "its level is raised" "$DM" workspaces delegate alice --to bob --can run --yes
equals "$(in_alice "run bob 'whoami; exit 7'; echo code \$?")" "$(printf 'bob\ncode 7')" "it runs a command as the other account, and gets its exit code" || true
refused "it reaches no workspace it was not given" "does not work in carol" in_alice "run carol id"
for path in /v1/machines /v1/config /v1/private /v1/events; do
  OUT=$(on_vm "sudo -iu alice /usr/local/libexec/devmachine/devmachine hub get --hub http://127.0.0.1:$P1 $path")
  case "$OUT" in *"answered 401"* | *"answered 403"*) pass "$path stays closed to it" ;; *) fail "$path stays closed to it"; show_got "$OUT" ;; esac
done
check "the agent there finds the skill" on_vm "grep -q 'delegate list' /home/alice/.claude/skills/work-in-other-workspaces/SKILL.md"
check "nothing about it is in the repository" sh -c "! grep -rq delegate '$DEVMACHINE_CONFIG' --include='*.yml' --exclude-dir=packages --exclude-dir=cache"

hub_shows() { "$DM" hub get --hub "http://127.0.0.1:$1" /v1/machines | grep -q "$2"; }
hub_misses() { ! hub_shows "$1" "$2"; }

# ---- the split ------------------------------------------------------------

refused "a split is refused while a hub is too old" "hub2: is too old" "$DM" config split --yes
check "the refused split changed nothing" sh -c "! test -e '$DEVMACHINE_CONFIG/private.yml' && git -C '$DEVMACHINE_CONFIG' diff --quiet"
start_hub 2 new || die "could not update hub2"
wait_for "hub2 updated" answers "$P2"
check "the split sends the private layer to both hubs" "$DM" config split --yes
contains "$(in_alice list 2>&1)" "bob" "the delegate outlives the split" || true
check "hub1 still answers before the repository moves" hub_shows "$P1" '"port":'"$PORT"
check "hub sync pushes the split" "$DM" hub sync
split_on() { on_vm "test -e /var/lib/hub$1/config/private.yml && grep -q update-the-devmachine-cli /var/lib/hub$1/config/config.yml"; }
wait_for "hub1 to use the split" split_on 1
wait_for "hub2 to use the split" split_on 2
check "hub1 answers from the split configuration" hub_shows "$P1" '"port":'"$PORT"
check "hub2 answers from the split configuration" hub_shows "$P2" '"port":'"$PORT"
TRACKED=$(on_vm "git -C /srv/config.git show main:config.yml")
refutes "$TRACKED" "127.0.0.1" "the repository no longer holds an address" || true
refutes "$TRACKED" "example.com" "the repository no longer holds the domain" || true
HUBS_TRACKED=$(on_vm "git -C /srv/config.git show main:hub.yml")
contains "$HUBS_TRACKED" "format: 2" "hub.yml keeps the hubs' names and keys only" || true
refutes "$HUBS_TRACKED" "127.0.0.1:$P1" "the repository no longer holds a hub's address" || true
check "the repository does not track private.yml" sh -c "! git -C '$DEVMACHINE_CONFIG' ls-files | grep -q private.yml"
check "a hub keeps its copy readable by its account only" on_vm 'test "$(stat -c %a /var/lib/hub1/private-layer.json /var/lib/hub1/config/private.yml | sort -u)" = 600'

# ---- a second computer --------------------------------------------------

git clone -q "ssh://$VM_USER@127.0.0.1/srv/config.git" "$DESK_CONFIG" >"$SCENARIO_LOG_DIR/clone.log" 2>&1 || die "could not clone"
refused "without the private layer it says what to run" "devmachine config sync" desktop machines list
refused "without the private layer it asks for a hub's address" "config sync --hub" desktop config sync
check "config sync takes the private layer from a hub" desktop config sync --hub "http://127.0.0.1:$P1"
contains "$(desktop machines list 2>&1)" "127.0.0.1" "the second computer knows the machine's address" || true
OLD_OUT=$(on_vm "DEVMACHINE_STATE=/tmp/oldstate DEVMACHINE_CONFIG=/var/lib/hub1/config /usr/local/libexec/devmachine/old hub get --hub http://127.0.0.1:$P1 /v1/private")
refutes "$OLD_OUT" "$PORT" "an unknown key does not read the private layer" || true

# ---- a setting its package calls private ------------------------------------

"$DM" packages new gate --scope machine --into "$DEVMACHINE_CONFIG/packages" >"$SCENARIO_LOG_DIR/gate.log" 2>&1 \
  && printf 'variables:\n  from:\n    summary: Who may call.\n    default: ""\n    private: true\n' >>"$DEVMACHINE_CONFIG/packages/gate/package.yml" \
  && "$DM" packages add gate --machine "$VM" --yes >>"$SCENARIO_LOG_DIR/gate.log" 2>&1 || die "could not add the gate package"
check "a private setting is set after the split" "$DM" machines edit "$VM" --set gate.from=100.64.0.77 --yes
check "it is in private.yml" grep -q 100.64.0.77 "$DEVMACHINE_CONFIG/private.yml"
check "it is not in config.yml" sh -c "! grep -q 100.64.0.77 '$DEVMACHINE_CONFIG/config.yml'"
check "hub sync pushes the change" "$DM" hub sync
GATE_TRACKED=$(on_vm "git -C /srv/config.git show main:config.yml")
contains "$GATE_TRACKED" "gate" "the repository has the gate package" || true
refutes "$GATE_TRACKED" "100.64.0.77" "the repository never gets the setting" || true
gate_on() { on_vm "grep -q 100.64.0.77 /var/lib/hub$1/config/private.yml"; }
wait_for "hub1 to hold the setting" gate_on 1
wait_for "hub2 to hold the setting" gate_on 2
check "the second computer pulls the repository" desktop hub sync
check "the second computer takes it" desktop config sync
check "the second computer holds the setting" grep -q 100.64.0.77 "$DESK_CONFIG/private.yml"
check "and its configuration loads with it" desktop machines list
refused "a CLI from before stops instead of reading half" "update the CLI" "$SCENARIO_DIR/before-settings/devmachine" machines list

# ---- changes on both ------------------------------------------------------

check "one computer changes the machine's location" "$DM" machines edit "$VM" --location office --yes
"$DM" hub sync >/dev/null 2>&1
python3 - "$DEVMACHINE_CONFIG/private.yml" "$DESK_CONFIG/private.yml" <<'EOF'
import sys
for path, old, new in ((sys.argv[1], "domain: example.com", "domain: example.org"), (sys.argv[2], "- 127.0.0.1", "- 127.0.0.1\n      - 203.0.113.9")):
    s = open(path).read()
    assert old in s, s
    open(path, "w").write(s.replace(old, new, 1))
EOF
check "the first computer sends its change" "$DM" config sync
JOINED=$(desktop hub sync 2>&1)
contains "$JOINED" "Joined with what other devices changed" "the next command joins the second computer's change with it" || true
"$DM" config sync >/dev/null 2>&1
if grep -q example.org "$DEVMACHINE_CONFIG/private.yml" && grep -q 203.0.113.9 "$DEVMACHINE_CONFIG/private.yml" \
  && grep -q example.org "$DESK_CONFIG/private.yml" && grep -q 203.0.113.9 "$DESK_CONFIG/private.yml"; then
  pass "both computers hold both changes"
else
  fail "both computers hold both changes"
fi
wait_for "hub1 to use them" hub_shows "$P1" 203.0.113.9
wait_for "hub2 to use them" hub_shows "$P2" 203.0.113.9
pass "both hubs answer with both changes"

# ---- a hub that was away --------------------------------------------------

on_vm "systemctl stop devmachine-hub2" >/dev/null
sed -i.bak 's/203.0.113.9/203.0.113.10/' "$DEVMACHINE_CONFIG/private.yml" && rm -f "$DEVMACHINE_CONFIG/private.yml.bak"
contains "$("$DM" config path 2>&1; "$DM" config sync 2>&1)" "hub2 was left out" "a hub that is down is named" || true
start_hub 2 new || die "could not start hub2 again"
wait_for "hub2 again" answers "$P2"
wait_for "hub2 to copy what it missed" hub_shows "$P2" 203.0.113.10
pass "the hub that was away copies the layer from the other one"

# ---- a new computer, in one command ----------------------------------------

LAP_CONFIG="$SCENARIO_DIR/laptop-config"
LAP_STATE="$SCENARIO_DIR/laptop"
mkdir -p "$LAP_STATE"
laptop() {
  DEVMACHINE_CONFIG="$LAP_CONFIG" DEVMACHINE_STATE="$LAP_STATE" "$DM" "$@"
}
# The operator's keys are out of sight, as they would be on another computer.
mv "$DEVMACHINE_CONFIG/keys" "$SCENARIO_DIR/operator-keys"
JOIN=$(laptop device join "ssh://$VM_USER@127.0.0.1/srv/config.git" --name laptop --none --hub "http://127.0.0.1:$P1" 2>&1)
JOIN_RC=$?
printf '%s\n' "$JOIN" >"$SCENARIO_LOG_DIR/device-join.log"
equals "$JOIN_RC" "0" "device join brings a new computer in" || show_got "$JOIN"
contains "$JOIN" "alice: authorized." "the hub authorizes the new computer's key in a workspace" || true
check "the new computer has a key of its own" test -f "$LAP_CONFIG/keys/$VM"
equals "$(laptop run --workspace alice -- whoami 2>&1)" "alice" "it reaches the workspace over SSH with its own key" || true
contains "$JOIN" "devmachine run --machine $VM --" "it says how to authorize the administrator login" || true
AGAIN=$(laptop device join "ssh://$VM_USER@127.0.0.1/srv/config.git" --none --hub "http://127.0.0.1:$P1" 2>&1)
contains "$AGAIN" "already has its key" "a second join leaves the key alone" || true
mv "$SCENARIO_DIR/operator-keys" "$DEVMACHINE_CONFIG/keys"
"$DM" hub sync >/dev/null 2>&1

# ---- a removed device -------------------------------------------------------

check "the second computer is removed" "$DM" auth rm desktop
"$DM" hub sync >/dev/null 2>&1
removed() { ! desktop hub get --hub "http://127.0.0.1:$P1" /v1/health; }
wait_for "hub1 to stop trusting it" removed
refused "a removed computer no longer reads the private layer" "no hub gave" desktop config sync
check "the operator still does" "$DM" config sync

contains "$(in_alice list 2>&1)" "bob" "the delegate outlives a device that was removed" || true
check "the delegate is removed" "$DM" workspaces delegate alice --remove
refused "it is out at once" "not a delegate" in_alice list
OUT=$(on_vm "sudo -iu alice /usr/local/libexec/devmachine/devmachine hub get --hub http://127.0.0.1:$P1 /v1/workspaces")
contains "$OUT" "401" "its key opens nothing any more" || true
check "its skill is gone" on_vm "! test -e /home/alice/.claude/skills/work-in-other-workspaces"

# ---- and back ---------------------------------------------------------------

check "config join puts it back" "$DM" config join
"$DM" hub sync >/dev/null 2>&1
joined_on() { on_vm "! test -e /var/lib/hub$1/config/private.yml && grep -q $PORT /var/lib/hub$1/config/config.yml"; }
wait_for "hub1 to use the whole file" joined_on 1
wait_for "hub2 to use the whole file" joined_on 2
check "the hubs answer from the whole file again" hub_shows "$P2" '"port":'"$PORT"
check "join puts the private setting back in config.yml" grep -q 100.64.0.77 "$DEVMACHINE_CONFIG/config.yml"
check "join puts the hubs' addresses back in hub.yml" grep -q "127.0.0.1:$P2" "$DEVMACHINE_CONFIG/hub.yml"

scenario_done 74 "private-layer"
