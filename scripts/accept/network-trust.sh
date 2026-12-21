#!/usr/bin/env bash
# The trust proof: pairing, the trust registry and the sentinel's check of the
# asking device, run for real against one disposable VM.
#
# The hub runs on the VM as a service on a loopback port, as in
# network-upgrade. Lima forwards that port to this computer, so the CLI here
# and the sentinel there reach it at the same address. The machine's sentinel
# is enrolled with `pair join` run on the VM, a second device pairs from this
# computer with a state directory of its own, and then the registry takes
# over: `auth registry init`, the hub restarted with the anchor, the sentinel
# deployed again with the registry's head and a cut-over in the past, and the
# recovery key used to remove a device and to replace itself. Nothing here
# touches the configuration, device key or hubs of the computer running it.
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

VM="devmachine-accept-${ACCEPT_RUN_ID:?ACCEPT_RUN_ID is required}-trust"
require_accept_vm "$VM" || exit 1

SCENARIO_DIR=$(mktemp -d "$ACCEPT_RUN_DIR/network-trust.XXXXXX")
DEVMACHINE_CONFIG=$(mktemp -d "$SCENARIO_DIR/config.XXXXXX")
SCENARIO_LOG_DIR="$SCENARIO_DIR/logs"
DEVMACHINE_STATE="$SCENARIO_DIR/device"
XDG_STATE_HOME="$SCENARIO_DIR/state"
LAPTOP_STATE="$SCENARIO_DIR/laptop"
SPARE_STATE="$SCENARIO_DIR/spare"
mkdir -p "$SCENARIO_LOG_DIR" "$DEVMACHINE_STATE" "$XDG_STATE_HOME" "$LAPTOP_STATE" "$SPARE_STATE"
export DEVMACHINE_CONFIG DEVMACHINE_STATE XDG_STATE_HOME

BACKGROUND=""
cleanup_trust() {
  for pid in $BACKGROUND; do kill "$pid" 2>/dev/null || true; done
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
trap cleanup_trust EXIT
trap 'cleanup_trust; exit 130' INT TERM

die() {
  echo "$1" >&2
  last=$(ls -t "$SCENARIO_LOG_DIR"/*.log 2>/dev/null | head -1)
  [ -n "$last" ] && { echo "--- last lines of $(basename "$last")" >&2; tail -40 "$last" >&2; }
  exit 1
}

if [ -z "${DEVMACHINE_ACCEPT_BIN:-}" ] || [ ! -x "$DEVMACHINE_ACCEPT_BIN" ]; then
  die "DEVMACHINE_ACCEPT_BIN must name the local acceptance CLI"
fi
if [ -z "${PACKAGES:-}" ] || [ ! -d "$PACKAGES/packages/workspace" ]; then
  die "PACKAGES must name a packages checkout with the workspace package"
fi
command -v go >/dev/null 2>&1 || die "the trust scenario builds the CLI for Linux and needs go"

case "$(uname -m)" in
  arm64 | aarch64) ARCH=arm64 ;;
  x86_64 | amd64) ARCH=amd64 ;;
  *) die "no Linux build for $(uname -m)" ;;
esac
DM="$DEVMACHINE_ACCEPT_BIN"
DM_LINUX="$SCENARIO_DIR/devmachine-linux"
HUBCALL="$SCENARIO_DIR/hubcall"
(cd "$ROOT" && GOOS=linux GOARCH=$ARCH CGO_ENABLED=0 go build -o "$DM_LINUX" ./cmd/devmachine \
  && go build -o "$HUBCALL" ./scripts/accept/hubcall) \
  >"$SCENARIO_LOG_DIR/build.log" 2>&1 || die "could not build the CLI for Linux"

on_vm() {
  limactl shell --workdir / "$VM" -- sudo sh -c "$1" 2>&1
}
copy_to_vm() {
  limactl copy "$1" "$VM:$2"
}
# hubcall sends a write through the hub as the app does: signed by the device
# whose state directory comes first, or with the hub's client token when it is "-".
hubcall() {
  dir=$1
  shift
  if [ "$dir" = - ]; then
    HUBCALL_TOKEN="$TOKEN" "$HUBCALL" "$@"
  else
    DEVMACHINE_STATE="$dir" HUBCALL_TOKEN= "$HUBCALL" "$@"
  fi
}
# as_device runs the CLI with another device's state directory.
as_device() {
  dir=$1
  shift
  DEVMACHINE_STATE="$dir" "$DM" "$@"
}
wait_for() {
  what=$1
  shift
  for _ in $(seq 1 90); do
    if "$@" >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  die "timed out waiting for $what"
}
# check runs a command and records whether it succeeded.
check() {
  name=$1
  shift
  if "$@" >>"$SCENARIO_LOG_DIR/checks.log" 2>&1; then pass "$name"; else fail "$name"; fi
}
# within_10s records whether a command succeeds within ten seconds.
within_10s() {
  name=$1
  shift
  for _ in $(seq 1 10); do
    if "$@" >>"$SCENARIO_LOG_DIR/checks.log" 2>&1; then pass "$name"; return 0; fi
    sleep 1
  done
  fail "$name"
}
# refused records whether a command fails with the given text in its output,
# so a bad flag or a hub that is down does not pass for a refusal.
refused() {
  name=$1
  want=$2
  shift 2
  if out=$("$@" 2>&1); then
    printf '%s\n' "$out" >>"$SCENARIO_LOG_DIR/checks.log"
    fail "$name"
    show_got "$out"
    return
  fi
  printf '%s\n' "$out" >>"$SCENARIO_LOG_DIR/checks.log"
  contains "$out" "$want" "$name" || true
}
# redact hides recovery keys before output reaches a log.
redact() {
  sed -E 's/devmachine-recovery-[A-Za-z0-9_:-]+/devmachine-recovery-<redacted>/g'
}

# ---- a machine, a workspace and this device in auth.yml ---------------------

accept_create_local "$VM" >"$SCENARIO_LOG_DIR/create.log" 2>&1 || die "could not create $VM"
CLOUD_INIT=$(limactl shell "$VM" -- cloud-init status --wait 2>&1 || true)
case "$CLOUD_INIT" in
  *"status: done"*) ;;
  *) die "$VM did not finish cloud-init: $CLOUD_INIT" ;;
esac
# Unattended upgrades restart services mid-scenario through needrestart.
on_vm "systemctl stop unattended-upgrades apt-daily.timer apt-daily-upgrade.timer; systemctl kill unattended-upgrades" \
  >/dev/null 2>&1 || true
PORT=$(limactl list --format '{{.SSHLocalPort}}' "$VM")
[ -n "$PORT" ] || die "$VM never received an SSH port"

printf '%s\n' "$VM" "127.0.0.1" "root" "$PORT" "example.com" "y" "1" "devmachine" \
  | "$DM" setup --no-essentials --no-aliases >"$SCENARIO_LOG_DIR/setup.log" 2>&1 \
  || die "could not set up $VM"
mkdir -p "$DEVMACHINE_CONFIG/packages"
cp -R "$PACKAGES/packages/workspace" "$DEVMACHINE_CONFIG/packages/"
"$DM" workspaces new alice --packages workspace --yes >"$SCENARIO_LOG_DIR/ws.log" 2>&1 || die "could not add alice"
"$DM" sync --yes >"$SCENARIO_LOG_DIR/sync.log" 2>&1 || die "could not sync $VM"
"$DM" device name operator >"$SCENARIO_LOG_DIR/device.log" 2>&1 || die "could not name this device"
"$DM" auth join >"$SCENARIO_LOG_DIR/join.log" 2>&1 || die "could not trust this device"

# ---- the hub, with pairing on ----------------------------------------------

# A port nothing on this computer answers yet, so the CLI cannot reach another hub.
while :; do
  HUB_PORT=$((20000 + RANDOM % 20000))
  curl -s -o /dev/null --max-time 1 "http://127.0.0.1:$HUB_PORT/" || break
done
HUB="http://127.0.0.1:$HUB_PORT"
HUB_STATE=/var/lib/devmachine-hub
copy_to_vm "$DM_LINUX" /tmp/devmachine >/dev/null 2>&1 || die "could not copy the CLI to $VM"
on_vm "set -e; mkdir -p /usr/local/libexec/devmachine; install -m 0755 /tmp/devmachine /usr/local/libexec/devmachine/devmachine; \
  install -m 0755 /tmp/devmachine /usr/local/bin/devmachine; mkdir -p $HUB_STATE; chmod 700 $HUB_STATE" \
  >"$SCENARIO_LOG_DIR/hub-binary.log" || die "could not install the CLI on $VM"
HUB_KEY=$(on_vm "DEVMACHINE_STATE=$HUB_STATE /usr/local/libexec/devmachine/devmachine device name $VM-hub >/dev/null && \
  DEVMACHINE_STATE=$HUB_STATE /usr/local/libexec/devmachine/devmachine --format json device show" \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])') || die "could not read the hub's key"
TOKEN=$(on_vm "DEVMACHINE_STATE=$HUB_STATE /usr/local/libexec/devmachine/devmachine --format json remote token add phone \
  --token-file $HUB_STATE/tokens" | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])') \
  || die "could not make a client token on the hub"
HUB_FLAGS="--pairing --token-file $HUB_STATE/tokens"
cat >"$DEVMACHINE_CONFIG/hub.yml" <<EOF
format: 1
hubs:
  - name: $VM-hub
    address: $HUB
    key: $HUB_KEY
    since: 2026-12-18T00:00:00Z
EOF

push_config_to_hub() {
  tar -C "$DEVMACHINE_CONFIG" --exclude .git -czf "$SCENARIO_DIR/config.tgz" . \
    && copy_to_vm "$SCENARIO_DIR/config.tgz" /tmp/config.tgz >/dev/null 2>&1 \
    && on_vm "set -e; rm -rf $HUB_STATE/config; mkdir -p $HUB_STATE/config; \
      tar -xzf /tmp/config.tgz -C $HUB_STATE/config" >/dev/null
}
# start_hub writes the hub's unit with the given extra flags and (re)starts it.
# It stops the hub and waits before starting it again: Lima drops its port
# forward when a port closes and can miss one that opens again at once.
start_hub() {
  on_vm "set -e; printf '%s' '[Unit]
Description=Devmachine hub
After=network-online.target

[Service]
Environment=DEVMACHINE_STATE=$HUB_STATE
Environment=DEVMACHINE_CONFIG=$HUB_STATE/config
ExecStart=/usr/local/libexec/devmachine/devmachine hub serve --listen 127.0.0.1:$HUB_PORT $1
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
' > /etc/systemd/system/devmachine-hub.service; systemctl daemon-reload; systemctl enable devmachine-hub; systemctl stop devmachine-hub; sleep 4; systemctl start devmachine-hub" \
    >>"$SCENARIO_LOG_DIR/hub-service.log"
}
hub_answers() {
  "$DM" hub get --hub "$HUB" /v1/health
}
push_config_to_hub || die "could not copy the configuration to the hub"
start_hub "$HUB_FLAGS" || die "could not start the hub"
wait_for "the hub to answer at $HUB" hub_answers

sentinel_online() {
  "$DM" hub get /v1/machines 2>/dev/null | python3 -c '
import json, sys
rows = [r for r in json.load(sys.stdin)["machines"] if r["name"] == sys.argv[1]]
sys.exit(0 if rows and rows[0].get("online") else 1)' "$VM"
}

# ---- the machine enrolls itself with pair join ------------------------------

TICKET=$("$DM" --format json pair new --machine "$VM" 2>"$SCENARIO_LOG_DIR/pair-new-machine.err") \
  || die "pair new --machine failed: $(cat "$SCENARIO_LOG_DIR/pair-new-machine.err")"
MACHINE_LINK=$(printf '%s' "$TICKET" | python3 -c 'import json,sys; print(json.load(sys.stdin)["link"])')
contains "$MACHINE_LINK" "as=machine" "a machine's link says it enrolls a machine" || true
limactl shell --workdir / "$VM" -- sudo /usr/local/bin/devmachine pair join "$MACHINE_LINK" --yes \
  >"$SCENARIO_LOG_DIR/pair-join-machine.log" 2>&1 &
BACKGROUND="$BACKGROUND $!"
MACHINE_JOIN=$!
code_in() {
  sed -n 's/^  Code: //p' "$1" | head -1
}
wait_for "the machine to show its code" sh -c "grep -q 'Code:' '$SCENARIO_LOG_DIR/pair-join-machine.log'"
MACHINE_CODE=$(code_in "$SCENARIO_LOG_DIR/pair-join-machine.log")
PENDING=$("$DM" --format json pair pending 2>&1)
printf '%s\n' "$PENDING" >"$SCENARIO_LOG_DIR/pending-machine.json"
refutes "$PENDING" "$MACHINE_CODE" "pair pending does not show the code" || true
MACHINE_ID=$(printf '%s' "$PENDING" | python3 -c '
import json, sys
rows = json.load(sys.stdin)
rows = rows.get("requests", rows) if isinstance(rows, dict) else rows
print([r for r in rows if r["role"] == "sentinel"][0]["id"])') || die "no machine waiting: $PENDING"
refused "approving the machine with a wrong code is refused" "the code does not match" "$DM" pair approve "$MACHINE_ID" --code "000 000"
check "approving the machine with its code works" "$DM" pair approve "$MACHINE_ID" --code "$MACHINE_CODE"
push_config_to_hub || die "could not copy the new trust to the hub"
wait_for "the machine's pair join to finish" sh -c "! kill -0 $MACHINE_JOIN 2>/dev/null"
if wait "$MACHINE_JOIN"; then pass "the machine's pair join finishes once approved"; else fail "the machine's pair join finishes once approved"; fi
wait_for "the paired sentinel to come online" sentinel_online
pass "the sentinel enrolled by pairing is online through the hub"

# ---- a second device pairs, then is revoked --------------------------------

LAPTOP_TICKET=$("$DM" --format json pair new --name laptop 2>"$SCENARIO_LOG_DIR/pair-new.err") \
  || die "pair new failed: $(cat "$SCENARIO_LOG_DIR/pair-new.err")"
LAPTOP_LINK=$(printf '%s' "$LAPTOP_TICKET" | python3 -c 'import json,sys; print(json.load(sys.stdin)["link"])')
DEVMACHINE_STATE="$LAPTOP_STATE" "$DM" pair join "$LAPTOP_LINK" >"$SCENARIO_LOG_DIR/pair-join-laptop.log" 2>&1 &
BACKGROUND="$BACKGROUND $!"
LAPTOP_JOIN=$!
wait_for "the laptop to show its code" sh -c "grep -q 'Code:' '$SCENARIO_LOG_DIR/pair-join-laptop.log'"
LAPTOP_CODE=$(code_in "$SCENARIO_LOG_DIR/pair-join-laptop.log")
LAPTOP_ID=$("$DM" --format json pair pending 2>/dev/null | python3 -c '
import json, sys
rows = json.load(sys.stdin)
rows = rows.get("requests", rows) if isinstance(rows, dict) else rows
print([r for r in rows if r["name"] == "laptop"][0]["id"])') || die "the laptop is not waiting"
refused "the laptop cannot read the hub before it is approved" "401" as_device "$LAPTOP_STATE" hub get --hub "$HUB" /v1/machines
check "approving the laptop with its code works" "$DM" pair approve "$LAPTOP_ID" --code "$LAPTOP_CODE"
push_config_to_hub || die "could not copy the laptop's trust to the hub"
wait_for "the laptop's pair join to finish" sh -c "! kill -0 $LAPTOP_JOIN 2>/dev/null"
if wait "$LAPTOP_JOIN"; then pass "the laptop's pair join finishes once approved"; else fail "the laptop's pair join finishes once approved"; fi
check "the paired laptop reads the hub" as_device "$LAPTOP_STATE" hub get --hub "$HUB" /v1/machines
check "pair revoke cuts the laptop off" "$DM" pair revoke laptop
push_config_to_hub || die "could not copy the revocation to the hub"
refused "the revoked laptop can no longer read the hub" "401" as_device "$LAPTOP_STATE" hub get --hub "$HUB" /v1/machines
start_hub "$HUB_FLAGS" || die "could not restart the hub"
wait_for "the hub to answer again" hub_answers
refused "the revoked laptop stays out after the hub restarts" "401" as_device "$LAPTOP_STATE" hub get --hub "$HUB" /v1/machines

# ---- the trust registry takes over -----------------------------------------

INIT=$("$DM" auth registry init --yes 2>&1)
printf '%s\n' "$INIT" | redact >"$SCENARIO_LOG_DIR/registry-init.log"
RECOVERY=$(printf '%s\n' "$INIT" | sed -n '/The recovery key/{n;n;p;}' | sed 's/^ *//')
ANCHOR=$(printf '%s\n' "$INIT" | sed -n 's/^The registry.s anchor: //p')
[ -n "$RECOVERY" ] && [ -n "$ANCHOR" ] || die "registry init printed no recovery key or anchor"
pass "auth registry init prints the recovery key and the anchor"
if grep -rqF "$RECOVERY" "$DEVMACHINE_STATE" "$XDG_STATE_HOME" "$DEVMACHINE_CONFIG"; then
  fail "the recovery key is written nowhere in the device's state or configuration"
else
  pass "the recovery key is written nowhere in the device's state or configuration"
fi

start_hub "$HUB_FLAGS --trust-anchor $ANCHOR" || die "could not restart the hub with the anchor"
# Before the genesis entry arrives, a hub with an anchor trusts nobody: only
# where its log stands answers.
wait_for "the hub to answer with the anchor" curl -fsS "$HUB/v1/trust/head"
refused "a hub waiting for its log answers no device" "401" "$DM" hub get /v1/machines
check "auth registry push sends the log to the hub" "$DM" auth registry push
STATUS=$("$DM" auth registry status 2>&1)
printf '%s\n' "$STATUS" >"$SCENARIO_LOG_DIR/registry-status.log"
contains "$STATUS" "$ANCHOR" "auth registry status names the anchor" || true
check "the operator reads the hub under the registry" "$DM" hub get /v1/machines

# The sentinel again, now with the registry's head and a cut-over already past:
# from here on, it runs only what a trusted device signed.
ENTRIES=$(wc -l <"$DEVMACHINE_STATE/trust.jsonl" | tr -d ' ')
DEPLOY=$("$DM" sentinel deploy "$VM" --binary "$DM_LINUX" --hub-commands-until 2026-01-01T00:00:00Z 2>&1)
DEPLOY_OK=$?
printf '%s\n' "$DEPLOY" >"$SCENARIO_LOG_DIR/sentinel-deploy.log"
if [ "$DEPLOY_OK" -eq 0 ]; then pass "sentinel deploy with the registry works"; else fail "sentinel deploy with the registry works"; fi
UNIT=$(on_vm "systemctl cat devmachine-sentinel")
printf '%s\n' "$UNIT" >"$SCENARIO_LOG_DIR/sentinel-unit.log"
contains "$UNIT" "--trust-anchor $ANCHOR" "the sentinel checks devices against the anchor" || true
# The sentinel keeps the key the registry already trusts, so the deploy pins
# the head this device held when it ran.
contains "$UNIT" "--trust-head $ENTRIES:" "the sentinel pins the head the deploy verified" || true
contains "$UNIT" "--hub-commands-until 2026-01-01T00:00:00Z" "the sentinel carries the cut-over" || true
check "auth registry push sends the sentinel's entry" "$DM" auth registry push
wait_for "the sentinel to come online under the registry" sentinel_online
pass "the sentinel is online under the registry"

SESSIONS="$HUB/v1/workspaces/alice/sessions"
within_10s "a session this device signed runs through the hub past the cut-over, within 10s of the deploy" \
  hubcall "$DEVMACHINE_STATE" POST "$SESSIONS" '{"name":"signed-work"}'
check "the signed session runs on the machine" on_vm "sudo -u alice tmux has-session -t signed-work"
check "the sentinel keeps the changes it ran on disk" on_vm "test -s /var/lib/devmachine-sentinel/seen-changes"
refused "a token client cannot start a session past the cut-over" "stopped being run" \
  hubcall - POST "$SESSIONS" '{"name":"token-work"}'
refused "no session started for the token client" "can't find session" on_vm "sudo -u alice tmux has-session -t token-work"
check "a token client still reads the sessions" hubcall - GET "$HUB/v1/sessions?workspace=alice"
SCREEN="$HUB/v1/workspaces/alice/sessions/signed-work/screen"
check "the device reads a session's screen past the cut-over" hubcall "$DEVMACHINE_STATE" GET "$SCREEN"
refused "a token client cannot read a session's screen past the cut-over" "screen is read only" hubcall - GET "$SCREEN"
check "a session started over SSH still runs" "$DM" sessions new alice over-ssh
check "the session started over SSH runs on the machine" on_vm "sudo -u alice tmux has-session -t over-ssh"

on_vm "systemctl restart devmachine-sentinel" >/dev/null
wait_for "the sentinel to come back after a restart" sentinel_online
check "a signed session after the sentinel restarts runs" \
  hubcall "$DEVMACHINE_STATE" POST "$SESSIONS" '{"name":"after-restart"}'
check "the session after the restart runs on the machine" on_vm "sudo -u alice tmux has-session -t after-restart"

# ---- the recovery key ------------------------------------------------------

SPARE_KEY=$(as_device "$SPARE_STATE" --format json device show 2>/dev/null \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])') || true
if [ -z "$SPARE_KEY" ]; then
  as_device "$SPARE_STATE" device name spare >/dev/null 2>&1
  SPARE_KEY=$(as_device "$SPARE_STATE" --format json device show | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])')
fi
check "auth add trusts a spare device through the registry" "$DM" auth add spare --key "$SPARE_KEY"
wait_for "the spare device to read the hub" as_device "$SPARE_STATE" hub get --hub "$HUB" /v1/machines
pass "the spare device reads the hub once added"
check "the recovery key removes the spare device" sh -c "printf '%s\n' \"\$1\" | '$DM' auth registry recover --remove spare" _ "$RECOVERY"
wait_for "the hub to drop the spare device" sh -c "! DEVMACHINE_STATE='$SPARE_STATE' '$DM' hub get --hub '$HUB' /v1/machines"
pass "the removed device can no longer read the hub"
refused "the removed device cannot start a session" "401" hubcall "$SPARE_STATE" POST "$SESSIONS" '{"name":"spare-work"}'


# A device still trusted, which only a working recovery key can remove.
SPARE2_STATE="$SCENARIO_DIR/spare2"
mkdir -p "$SPARE2_STATE"
as_device "$SPARE2_STATE" device name spare2 >/dev/null 2>&1
SPARE2_KEY=$(as_device "$SPARE2_STATE" --format json device show | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])')
check "auth add trusts a second spare device" "$DM" auth add spare2 --key "$SPARE2_KEY"
wait_for "the second spare device to read the hub" as_device "$SPARE2_STATE" hub get --hub "$HUB" /v1/machines

ROTATED=$(printf '%s\n' "$RECOVERY" | "$DM" auth registry recover --rotate 2>&1)
printf '%s\n' "$ROTATED" | redact >"$SCENARIO_LOG_DIR/rotate.log"
contains "$ROTATED" "The recovery key is replaced" "the recovery key replaces itself" || true
NEW_RECOVERY=$(printf '%s\n' "$ROTATED" | grep -Eo 'devmachine-recovery-[A-Za-z0-9_:-]+' | head -1)
[ -n "$NEW_RECOVERY" ] && [ "$NEW_RECOVERY" != "$RECOVERY" ] || die "the rotation printed no new recovery key"
LISTED=$("$DM" auth list 2>&1)
contains "$LISTED" "Signed with the recovery key:" "auth list shows what the recovery key signed" || true
contains "$LISTED" "rotate-recovery" "auth list shows the recovery key replaced itself" || true
check "the hub announced the recovery key's use" on_vm "journalctl -u devmachine-hub --no-pager | grep -q 'The recovery key signed entry'"
if OLD=$(printf '%s\n' "$RECOVERY" | "$DM" auth registry recover --remove spare2 2>&1); then
  fail "the old recovery key no longer works"
else
  pass "the old recovery key no longer works"
fi
printf '%s\n' "$OLD" >>"$SCENARIO_LOG_DIR/checks.log"
if printf '%s\n' "$OLD" | grep -Eq '400 Bad Request: [a-z]'; then
  pass "the hub's refusal of the old recovery key says why"
else
  fail "the hub's refusal of the old recovery key says why"
fi
check "the device the old key tried to remove is still trusted" as_device "$SPARE2_STATE" hub get --hub "$HUB" /v1/machines
check "the new recovery key removes it" sh -c "printf '%s\n' \"\$1\" | '$DM' auth registry recover --remove spare2" _ "$NEW_RECOVERY"
wait_for "the hub to drop the second spare device" sh -c "! DEVMACHINE_STATE='$SPARE2_STATE' '$DM' hub get --hub '$HUB' /v1/machines"
pass "the device the new key removed can no longer read the hub"

# ---- a hub at a public address over plain http -----------------------------

refused "sentinel deploy refuses a public hub over plain http" "public address over plain http" \
  "$DM" sentinel deploy "$VM" --binary "$DM_LINUX" --hub http://203.0.113.7:7533 --hub-key "$HUB_KEY"
check "the sentinel still runs after the refused deploy" sentinel_online

# ---- a fork between two hubs ------------------------------------------------

# A second hub that exchanges with nobody, and a second principal. Each
# principal signs an entry at the same position on a different hub, so the
# logs part; a device that reads both follows the fork rule, and the one whose
# entry lost is told how to sign it again.
while :; do
  HUB2_PORT=$((20000 + RANDOM % 20000))
  [ "$HUB2_PORT" != "$HUB_PORT" ] || continue
  curl -s -o /dev/null --max-time 1 "http://127.0.0.1:$HUB2_PORT/" || break
done
HUB2="http://127.0.0.1:$HUB2_PORT"
HUB2_STATE=/var/lib/devmachine-hub2
HUB2_KEY=$(on_vm "set -e; mkdir -p $HUB2_STATE/config; chmod 700 $HUB2_STATE; cp -a $HUB_STATE/config/. $HUB2_STATE/config/; \
  printf 'format: 1\nhubs: []\n' > $HUB2_STATE/config/hub.yml; \
  DEVMACHINE_STATE=$HUB2_STATE /usr/local/libexec/devmachine/devmachine device name $VM-hub2 >/dev/null && \
  DEVMACHINE_STATE=$HUB2_STATE /usr/local/libexec/devmachine/devmachine --format json device show" \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])') || die "could not make the second hub's key"
on_vm "systemd-run --unit devmachine-hub2 -p Environment=DEVMACHINE_STATE=$HUB2_STATE -p Environment=DEVMACHINE_CONFIG=$HUB2_STATE/config \
  /usr/local/libexec/devmachine/devmachine hub serve --listen 127.0.0.1:$HUB2_PORT --trust-anchor $ANCHOR" \
  >>"$SCENARIO_LOG_DIR/hub-service.log" || die "could not start the second hub"
wait_for "the second hub to answer" curl -fsS "$HUB2/v1/trust/head"

hub_entry() {
  printf '  - name: %s\n    address: %s\n    key: %s\n    since: 2026-12-18T00:00:00Z\n' "$1" "$2" "$3"
}
ONLY1="$SCENARIO_DIR/config-hub1"; ONLY2="$SCENARIO_DIR/config-hub2"
for c in "$ONLY1" "$ONLY2"; do rm -rf "$c"; cp -R "$DEVMACHINE_CONFIG" "$c"; done
{ printf 'format: 1\nhubs:\n'; hub_entry "$VM-hub" "$HUB" "$HUB_KEY"; } >"$ONLY1/hub.yml"
{ printf 'format: 1\nhubs:\n'; hub_entry "$VM-hub2" "$HUB2" "$HUB2_KEY"; } >"$ONLY2/hub.yml"
hub_entry "$VM-hub2" "$HUB2" "$HUB2_KEY" >>"$DEVMACHINE_CONFIG/hub.yml"
check "auth registry push sends the log to the second hub" "$DM" auth registry push

PEER_STATE="$SCENARIO_DIR/peer"
mkdir -p "$PEER_STATE"
as_device "$PEER_STATE" device name peer >/dev/null 2>&1
PEER_KEY=$(as_device "$PEER_STATE" --format json device show | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])')
check "auth add trusts a second principal on both hubs" "$DM" auth add peer --key "$PEER_KEY"
check "the second principal takes the registry" as_device "$PEER_STATE" auth join --anchor "$ANCHOR"

# Now a fork whose two branches both revoke, which no hub settles on its own:
# each principal removes a different sentinel on a different hub.
for n in box-one box-two; do
  mkdir -p "$SCENARIO_DIR/$n"
  as_device "$SCENARIO_DIR/$n" device name "$n" >/dev/null 2>&1
  BOX_KEY=$(as_device "$SCENARIO_DIR/$n" --format json device show | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])')
  "$DM" auth add "$n" --role sentinel --key "$BOX_KEY" >>"$SCENARIO_LOG_DIR/checks.log" 2>&1 || die "could not add $n"
done
check "the operator removes box-one on the first hub only" env DEVMACHINE_CONFIG="$ONLY1" "$DM" auth rm box-one
check "the second principal removes box-two on the second hub only" env DEVMACHINE_CONFIG="$ONLY2" DEVMACHINE_STATE="$PEER_STATE" "$DM" auth rm box-two
STATUS=$("$DM" auth registry status 2>&1)
printf '%s\n' "$STATUS" >"$SCENARIO_LOG_DIR/fork-status.log"
contains "$STATUS" "forked: run \`devmachine auth registry resolve\`" "auth registry status names the fork the hubs cannot settle" || true
RESOLVED=$("$DM" auth registry resolve 2>&1)
printf '%s\n' "$RESOLVED" >"$SCENARIO_LOG_DIR/resolve.log"
contains "$RESOLVED" "remove box-two" "auth registry resolve carries the other branch's removal" || true
contains "$RESOLVED" "The fork is settled" "auth registry resolve settles the fork" || true
# The hubs exchange their logs now: the second takes the settled branch.
both_hubs() {
  { printf 'format: 1\nhubs:\n'; hub_entry "$VM-hub" "$HUB" "$HUB_KEY"; hub_entry "$VM-hub2" "$HUB2" "$HUB2_KEY"; } >"$SCENARIO_DIR/both-hubs.yml"
  copy_to_vm "$SCENARIO_DIR/both-hubs.yml" /tmp/both-hubs.yml >/dev/null 2>&1 \
    && on_vm "cp $HUB_STATE/config/hub.yml $HUB_STATE/hub.yml.kept; cp /tmp/both-hubs.yml $HUB_STATE/config/hub.yml; cp /tmp/both-hubs.yml $HUB2_STATE/config/hub.yml" >/dev/null
}
both_hubs || die "could not make the hubs exchange"
same_heads() { [ "$(curl -fsS "$HUB/v1/trust/head")" = "$(curl -fsS "$HUB2/v1/trust/head")" ]; }
wait_for "the second hub to take the settled branch" same_heads
pass "the second hub takes the settled branch at its next exchange"
on_vm "cp $HUB_STATE/hub.yml.kept $HUB_STATE/config/hub.yml; printf 'format: 1\nhubs: []\n' > $HUB2_STATE/config/hub.yml" >/dev/null \
  || die "could not stop the hubs exchanging"
THEIRS=$(as_device "$PEER_STATE" auth list 2>&1)
printf '%s\n' "$THEIRS" >>"$SCENARIO_LOG_DIR/resolve.log"
if printf '%s\n' "$THEIRS" | grep -Eq '^box-(one|two)' || printf '%s\n' "$THEIRS" | grep -q "cannot be merged\|registry resolve"; then
  fail "the second principal takes the settled branch, with both sentinels removed"
else
  pass "the second principal takes the settled branch, with both sentinels removed"
fi
STATUS=$("$DM" auth registry status 2>&1)
case "$STATUS" in
  *"registry resolve"*) fail "auth registry status no longer names a fork to resolve" ;;
  *) pass "auth registry status no longer names a fork to resolve" ;;
esac
for n in fork-a fork-b; do
  mkdir -p "$SCENARIO_DIR/$n"
  as_device "$SCENARIO_DIR/$n" device name "$n" >/dev/null 2>&1
done
KEY_A=$(as_device "$SCENARIO_DIR/fork-a" --format json device show | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])')
KEY_B=$(as_device "$SCENARIO_DIR/fork-b" --format json device show | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])')
check "the operator adds fork-a on the first hub only" env DEVMACHINE_CONFIG="$ONLY1" "$DM" auth add fork-a --key "$KEY_A"
check "the second principal adds fork-b on the second hub only" env DEVMACHINE_CONFIG="$ONLY2" DEVMACHINE_STATE="$PEER_STATE" "$DM" auth add fork-b --key "$KEY_B"

MINE=$("$DM" auth list 2>&1)
THEIRS=$(as_device "$PEER_STATE" auth list 2>&1)
printf '%s\n---\n%s\n' "$MINE" "$THEIRS" >"$SCENARIO_LOG_DIR/fork.log"
case "$MINE$THEIRS" in
  *"cannot be merged"*|*"does not keep the history"*) fail "both principals follow the merged log" ;;
  *) pass "both principals follow the merged log" ;;
esac
LOST=$(printf '%s\n%s\n' "$MINE" "$THEIRS" | grep -c "lost a fork" || true)
if [ "$LOST" -eq 1 ]; then pass "the principal whose entry lost is told, once"; else fail "the principal whose entry lost is told, once"; fi
contains "$MINE$THEIRS" "If you still want it, run: devmachine auth add fork-" "the losing principal is given the command to sign it again" || true
WINNER=$(printf '%s\n' "$MINE" | grep -Eo '^fork-[ab]' | head -1)
if [ -n "$WINNER" ] && [ "$(printf '%s\n' "$THEIRS" | grep -Eo '^fork-[ab]' | head -1)" = "$WINNER" ] \
  && [ "$(printf '%s\n' "$MINE" | grep -Ec '^fork-')" -eq 1 ]; then
  pass "both principals hold the same winning entry, and only it"
else
  fail "both principals hold the same winning entry, and only it"
fi

on_vm "systemctl stop devmachine-hub2" >/dev/null 2>&1 || true

scenario_done 71 "network-trust"
