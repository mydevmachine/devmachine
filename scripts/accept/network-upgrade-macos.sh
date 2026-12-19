#!/usr/bin/env bash
# The network upgrade proof on a Mac: a hub and a root sentinel running as
# LaunchDaemons from the last published release are brought to this build by
# `devmachine update`, and back by `update --rollback`, through launchd.
#
# Opt-in: it needs a macOS Lima VM to clone, which takes a 15 GB download to
# build once. Make it with
#
#   limactl create --name=devmachine-accept-macos --set '.mounts=[]' template:macos-15
#   limactl start devmachine-accept-macos
#
# give its account passwordless sudo (the password is in ~/password in the
# guest), and stop it. ACCEPT_MACOS_BASE names another one.
#
# The machine has no workspace: a fresh macOS has no tmux, and what this proves
# is the launchd side. The Linux scenario, network-upgrade, proves sessions.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
source "$ROOT/scripts/accept/common.sh"

if [ -z "${ACCEPT_RUN_DIR:-}" ]; then
  make_run_dir >/dev/null
  ACCEPT_OWNS_RUN_DIR=1
else
  ACCEPT_OWNS_RUN_DIR=0
fi

BASE=${ACCEPT_MACOS_BASE:-devmachine-accept-macos}
VM="devmachine-accept-${ACCEPT_RUN_ID:?ACCEPT_RUN_ID is required}-mac"
require_accept_vm "$BASE" || exit 1
require_accept_vm "$VM" || exit 1

SCENARIO_DIR=$(mktemp -d "$ACCEPT_RUN_DIR/network-upgrade-macos.XXXXXX")
DEVMACHINE_CONFIG=$(mktemp -d "$SCENARIO_DIR/config.XXXXXX")
SCENARIO_LOG_DIR="$SCENARIO_DIR/logs"
DEVMACHINE_STATE="$SCENARIO_DIR/device"
XDG_STATE_HOME="$SCENARIO_DIR/state"
mkdir -p "$SCENARIO_LOG_DIR" "$DEVMACHINE_STATE" "$XDG_STATE_HOME"
export DEVMACHINE_CONFIG DEVMACHINE_STATE XDG_STATE_HOME

cleanup_macos() {
  [ -n "${TUNNEL_PID:-}" ] && kill "$TUNNEL_PID" 2>/dev/null
  if [ "${KEEP_ACCEPT_VM:-0}" = 1 ]; then
    printf 'keeping acceptance VM %s\n' "$VM" >&2
  else
    limactl delete --force "$VM" >/dev/null 2>&1 || true
  fi
  rm -rf "$SCENARIO_DIR"
  if [ "$ACCEPT_OWNS_RUN_DIR" -eq 1 ]; then
    rm -rf "$ACCEPT_RUN_DIR"
  fi
}
trap cleanup_macos EXIT INT TERM

die() {
  echo "$1" >&2
  last=$(ls -t "$SCENARIO_LOG_DIR"/*.log 2>/dev/null | head -1)
  [ -n "$last" ] && { echo "--- last lines of $(basename "$last")" >&2; tail -40 "$last" >&2; }
  exit 1
}

[ "$(uname -s)" = Darwin ] || die "the macOS scenario runs on a Mac"
[ "$(uname -m)" = arm64 ] || die "the macOS scenario needs Apple silicon"
limactl list --quiet 2>/dev/null | grep -qx "$BASE" || die "no macOS VM $BASE to clone; see the top of this script"
command -v go >/dev/null 2>&1 || die "the macOS scenario builds the CLI and needs go"

FROM=${NETWORK_FROM:-$(curl -fsSL https://api.github.com/repos/mydevmachine/devmachine/releases/latest \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["tag_name"])')} \
  || die "could not find the last CLI release"
FROM_V=${FROM#v}
mkdir -p "$SCENARIO_DIR/old"
curl -fsSL -o "$SCENARIO_DIR/old/release.tar.gz" \
  "https://github.com/mydevmachine/devmachine/releases/download/$FROM/devmachine_${FROM_V}_darwin_arm64.tar.gz" \
  && tar -xzf "$SCENARIO_DIR/old/release.tar.gz" -C "$SCENARIO_DIR/old" devmachine \
  || die "could not download $FROM for darwin"
OLD="$SCENARIO_DIR/old/devmachine"
NEW_VERSION="${FROM_V%.*}.999"
NEW="$SCENARIO_DIR/new/devmachine"
mkdir -p "$SCENARIO_DIR/new"
(cd "$ROOT" && go build -ldflags "-X main.version=$NEW_VERSION" -o "$NEW" ./cmd/devmachine) \
  >"$SCENARIO_LOG_DIR/build.log" 2>&1 || die "could not build the CLI as $NEW_VERSION"

if [ "$(limactl list --format '{{.Status}}' "$BASE")" != Stopped ]; then
  limactl stop "$BASE" >/dev/null 2>&1 || die "could not stop $BASE to clone it"
fi
limactl clone --tty=false "$BASE" "$VM" >"$SCENARIO_LOG_DIR/clone.log" 2>&1 || die "could not clone $BASE"
limactl start --tty=false "$VM" >>"$SCENARIO_LOG_DIR/clone.log" 2>&1 || die "could not start $VM"
on_vm() {
  limactl shell --workdir / "$VM" -- sudo sh -c "$1" 2>&1
}
on_vm true >/dev/null || die "$VM gives its account no passwordless sudo"
PORT=$(limactl list --format '{{.SSHLocalPort}}' "$VM")
ADMIN=$(limactl shell "$VM" -- whoami)
LIMA_KEY="$HOME/.lima/_config/user"

cat >"$DEVMACHINE_CONFIG/config.yml" <<EOF
domain: example.com
machines:
  - name: mac
    hosts:
      - 127.0.0.1
    user: $ADMIN
    port: $PORT
    key: $LIMA_KEY
    location: local
EOF
"$OLD" machines trust mac --yes >"$SCENARIO_LOG_DIR/trust.log" 2>&1 || die "$FROM could not trust $VM's host key"
"$OLD" device name operator >"$SCENARIO_LOG_DIR/device.log" 2>&1 || die "$FROM could not name this device"
"$OLD" auth join >"$SCENARIO_LOG_DIR/join.log" 2>&1 || die "$FROM could not trust this device"

HUB_PORT=$((20000 + RANDOM % 20000))
HUB="http://127.0.0.1:$HUB_PORT"
STATE="/Library/Application Support/devmachine-hub"
BIN=/usr/local/libexec/devmachine/devmachine
limactl copy "$OLD" "$VM:/tmp/devmachine-old" >/dev/null 2>&1 || die "could not copy $FROM to $VM"
on_vm "set -e; mkdir -p /usr/local/libexec/devmachine; install -m 0755 /tmp/devmachine-old $BIN; \
  mkdir -p '$STATE'; chmod 700 '$STATE'" >"$SCENARIO_LOG_DIR/hub-binary.log" || die "could not install $FROM on $VM"
HUB_KEY=$(on_vm "DEVMACHINE_STATE='$STATE' $BIN device name mac-hub >/dev/null && DEVMACHINE_STATE='$STATE' $BIN --format json device show" \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])') || die "could not read the hub's key"
cat >"$DEVMACHINE_CONFIG/hub.yml" <<EOF
format: 1
hubs:
  - name: mac-hub
    address: $HUB
    key: $HUB_KEY
    since: 2026-12-18T00:00:00Z
EOF
push_config_to_hub() {
  tar -C "$DEVMACHINE_CONFIG" --exclude .git -czf "$SCENARIO_DIR/config.tgz" . \
    && limactl copy "$SCENARIO_DIR/config.tgz" "$VM:/tmp/config.tgz" >/dev/null 2>&1 \
    && on_vm "set -e; rm -rf '$STATE/config'; mkdir -p '$STATE/config'; tar -xzf /tmp/config.tgz -C '$STATE/config'" >/dev/null
}
push_config_to_hub || die "could not copy the configuration to the hub"
# Lima forwards no port from a macOS guest, so the hub's port comes here
# through an SSH tunnel; on the Mac the sentinel reaches it on loopback.
ssh -F "$HOME/.lima/$VM/ssh.config" -N -o ExitOnForwardFailure=yes \
  -L "127.0.0.1:$HUB_PORT:127.0.0.1:$HUB_PORT" "lima-$VM" >"$SCENARIO_LOG_DIR/tunnel.log" 2>&1 &
TUNNEL_PID=$!
on_vm "cat > /Library/LaunchDaemons/sh.mydevmachine.hub.plist <<'PLIST'
<?xml version=\"1.0\" encoding=\"UTF-8\"?>
<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">
<plist version=\"1.0\"><dict>
<key>Label</key><string>sh.mydevmachine.hub</string>
<key>ProgramArguments</key><array><string>$BIN</string><string>hub</string><string>serve</string><string>--listen</string><string>127.0.0.1:$HUB_PORT</string></array>
<key>EnvironmentVariables</key><dict><key>DEVMACHINE_STATE</key><string>$STATE</string><key>DEVMACHINE_CONFIG</key><string>$STATE/config</string></dict>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
<key>StandardErrorPath</key><string>$STATE/hub.log</string>
</dict></plist>
PLIST
launchctl bootstrap system /Library/LaunchDaemons/sh.mydevmachine.hub.plist" >"$SCENARIO_LOG_DIR/hub-service.log" || die "could not start the hub"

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
health_is() {
  "$NEW" hub get --hub "$HUB" /v1/health 2>/dev/null | python3 -c 'import json,sys; sys.exit(0 if json.load(sys.stdin)["version"] == sys.argv[1] else 1)' "$1"
}
sentinel_is() {
  "$1" hub get /v1/machines 2>/dev/null | python3 -c '
import json, sys
rows = [r for r in json.load(sys.stdin)["machines"] if r["name"] == "mac"]
sys.exit(0 if rows and rows[0].get("online") and rows[0].get("sentinel_version") == sys.argv[1] else 1)' "$2"
}
daemons_run() {
  on_vm "launchctl print system/sh.mydevmachine.hub | grep -q 'state = running' && launchctl print system/sh.mydevmachine.sentinel | grep -q 'state = running'"
}
check_network() {
  step=$1
  want=$2
  if sentinel_is "$NEW" "$want"; then pass "$step: the sentinel is online at $want"; else fail "$step: the sentinel is online at $want"; fi
  if health_is "$want"; then pass "$step: the hub answers as $want"; else fail "$step: the hub answers as $want"; fi
  if daemons_run >/dev/null 2>&1; then pass "$step: launchd runs both daemons"; else fail "$step: launchd runs both daemons"; fi
}

wait_for "the hub to answer at $HUB as $FROM_V" health_is "$FROM_V"
"$OLD" sentinel deploy mac --binary "$OLD" >"$SCENARIO_LOG_DIR/sentinel.log" 2>&1 || die "$FROM could not deploy the sentinel"
push_config_to_hub || die "could not copy the sentinel's trust to the hub"
on_vm "launchctl kickstart -k system/sh.mydevmachine.hub" >/dev/null
wait_for "the $FROM sentinel to come online" sentinel_is "$OLD" "$FROM_V"
check_network "built with $FROM" "$FROM_V"

UPDATED=$("$NEW" update --skip-cli --skip-packages --yes --binary "$NEW" 2>&1)
printf '%s\n' "$UPDATED" >"$SCENARIO_LOG_DIR/update.log"
contains "$UPDATED" "mac (hub and sentinel): upgraded $FROM_V → $NEW_VERSION" "update upgrades the Mac's hub and sentinel" || true
check_network "after update" "$NEW_VERSION"

AGAIN=$("$NEW" update --skip-cli --skip-packages --yes --binary "$NEW" 2>&1)
printf '%s\n' "$AGAIN" >"$SCENARIO_LOG_DIR/update-again.log"
contains "$AGAIN" "mac (hub and sentinel): current at $NEW_VERSION" "running update again finds nothing left to do" || true

ROLLED=$("$NEW" update --rollback mac 2>&1)
printf '%s\n' "$ROLLED" >"$SCENARIO_LOG_DIR/rollback.log"
contains "$ROLLED" "mac runs $FROM_V again." "update --rollback puts $FROM back through launchd" || true
check_network "after update --rollback" "$FROM_V"

scenario_done 12 "network-upgrade-macos"
