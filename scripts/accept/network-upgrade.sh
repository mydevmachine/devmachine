#!/usr/bin/env bash
# The network upgrade proof: a network built with the last published release
# (a hub, a machine with a root sentinel, two workspaces with a session each)
# is brought to this build by `devmachine update`, and back by
# `update --rollback`. At every step the sessions are still listed through the
# hub and still running on the machine.
#
# The hub runs on the same VM as the sentinel, as a service on a loopback
# port. Lima forwards that port to this computer, so the CLI here and the
# sentinel there reach it at the same address, and no tailnet is needed.
# Nothing here touches the configuration, device key or hubs of the computer
# running it: the CLI reads a scenario configuration and a scenario state
# directory.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
source "$ROOT/scripts/accept/common.sh"

if [ -z "${ACCEPT_RUN_DIR:-}" ]; then
  make_run_dir >/dev/null
  ACCEPT_OWNS_RUN_DIR=1
else
  ACCEPT_OWNS_RUN_DIR=0
fi

VM="devmachine-accept-${ACCEPT_RUN_ID:?ACCEPT_RUN_ID is required}-net"
require_accept_vm "$VM" || exit 1

SCENARIO_DIR=$(mktemp -d "$ACCEPT_RUN_DIR/network-upgrade.XXXXXX")
DEVMACHINE_CONFIG=$(mktemp -d "$SCENARIO_DIR/config.XXXXXX")
SCENARIO_LOG_DIR="$SCENARIO_DIR/logs"
DEVMACHINE_STATE="$SCENARIO_DIR/device"
XDG_STATE_HOME="$SCENARIO_DIR/state"
mkdir -p "$SCENARIO_LOG_DIR" "$DEVMACHINE_STATE" "$XDG_STATE_HOME"
export DEVMACHINE_CONFIG DEVMACHINE_STATE XDG_STATE_HOME

cleanup_network() {
  destroy_accept_vm "$VM" || true
  rm -rf "$SCENARIO_DIR"
  if [ "$ACCEPT_OWNS_RUN_DIR" -eq 1 ]; then
    rm -rf "$ACCEPT_RUN_DIR"
  fi
}
trap cleanup_network EXIT INT TERM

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
command -v go >/dev/null 2>&1 || die "the network upgrade scenario builds the CLI for Linux and needs go"

# This build, under a release version just above the last one, so it is
# compared, planned and noted the way the next release will be.

# The last published release, for this computer and for the VM. NETWORK_FROM
# names another one.
FROM=${NETWORK_FROM:-$(curl -fsSL https://api.github.com/repos/mydevmachine/devmachine/releases/latest \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["tag_name"])')} \
  || die "could not find the last CLI release"
FROM_V=${FROM#v}
case "$(uname -s)" in
  Darwin) HOST_OS=darwin ;;
  Linux) HOST_OS=linux ;;
  *) die "no release for $(uname -s)" ;;
esac
case "$(uname -m)" in
  arm64 | aarch64) ARCH=arm64 ;;
  x86_64 | amd64) ARCH=amd64 ;;
  *) die "no release for $(uname -m)" ;;
esac
fetch_release() {
  os=$1
  dest=$2
  mkdir -p "$dest"
  curl -fsSL -o "$dest/release.tar.gz" \
    "https://github.com/mydevmachine/devmachine/releases/download/$FROM/devmachine_${FROM_V}_${os}_${ARCH}.tar.gz" \
    && tar -xzf "$dest/release.tar.gz" -C "$dest" devmachine
}
fetch_release "$HOST_OS" "$SCENARIO_DIR/old-host" || die "could not download $FROM for $HOST_OS"
fetch_release linux "$SCENARIO_DIR/old-linux" || die "could not download $FROM for linux"
OLD="$SCENARIO_DIR/old-host/devmachine"
OLD_LINUX="$SCENARIO_DIR/old-linux/devmachine"
NEW_VERSION="${FROM_V%.*}.999"
NEW="$SCENARIO_DIR/new-host/devmachine"
NEW_LINUX="$SCENARIO_DIR/devmachine-linux"
mkdir -p "$SCENARIO_DIR/new-host"
(cd "$ROOT" && go build -ldflags "-X main.version=$NEW_VERSION" -o "$NEW" ./cmd/devmachine \
  && GOOS=linux GOARCH=$ARCH CGO_ENABLED=0 go build -ldflags "-X main.version=$NEW_VERSION" \
    -o "$NEW_LINUX" ./cmd/devmachine) >"$SCENARIO_LOG_DIR/build.log" 2>&1 \
  || die "could not build the CLI as $NEW_VERSION"

on_vm() {
  limactl shell --workdir / "$VM" -- sudo sh -c "$1" 2>&1
}
copy_to_vm() {
  limactl copy "$1" "$VM:$2"
}

# ---- the network as the last release builds it -------------------------

accept_create_local "$VM" >"$SCENARIO_LOG_DIR/create.log" 2>&1 || die "could not create $VM"
CLOUD_INIT=$(limactl shell "$VM" -- cloud-init status --wait 2>&1 || true)
case "$CLOUD_INIT" in
  *"status: done"*) ;;
  *) die "$VM did not finish cloud-init: $CLOUD_INIT" ;;
esac
PORT=$(limactl list --format '{{.SSHLocalPort}}' "$VM")
[ -n "$PORT" ] || die "$VM never received an SSH port"

printf '%s\n' "$VM" "127.0.0.1" "root" "$PORT" "example.com" "y" "1" "devmachine" \
  | "$OLD" setup --no-essentials --no-aliases >"$SCENARIO_LOG_DIR/setup.log" 2>&1 \
  || die "$FROM could not set up $VM"
mkdir -p "$DEVMACHINE_CONFIG/packages"
cp -R "$PACKAGES/packages/workspace" "$DEVMACHINE_CONFIG/packages/"
for ws in alice bob carol; do
  "$OLD" workspaces new "$ws" --packages workspace --yes >"$SCENARIO_LOG_DIR/ws-$ws.log" 2>&1 \
    || die "$FROM could not add $ws"
done
"$OLD" sync --yes >"$SCENARIO_LOG_DIR/sync.log" 2>&1 || die "$FROM could not sync $VM"

"$OLD" device name operator >"$SCENARIO_LOG_DIR/device.log" 2>&1 || die "$FROM could not name this device"
"$OLD" auth join >"$SCENARIO_LOG_DIR/join.log" 2>&1 || die "$FROM could not trust this device"

# The hub, as `hub deploy` leaves it, minus the tailnet and the git clone:
# the shared binary, its own key and a copy of the configuration, as a
# systemd service on a loopback port.
HUB_PORT=$((20000 + RANDOM % 20000))
HUB="http://127.0.0.1:$HUB_PORT"
copy_to_vm "$OLD_LINUX" /tmp/devmachine-old >/dev/null 2>&1 || die "could not copy $FROM to $VM"
on_vm "set -e; mkdir -p /usr/local/libexec/devmachine; install -m 0755 /tmp/devmachine-old /usr/local/libexec/devmachine/devmachine; \
  mkdir -p /var/lib/devmachine-hub; chmod 700 /var/lib/devmachine-hub" >"$SCENARIO_LOG_DIR/hub-binary.log" \
  || die "could not install $FROM on $VM"
HUB_KEY=$(on_vm "DEVMACHINE_STATE=/var/lib/devmachine-hub /usr/local/libexec/devmachine/devmachine device name $VM-hub >/dev/null && \
  DEVMACHINE_STATE=/var/lib/devmachine-hub /usr/local/libexec/devmachine/devmachine --format json device show" \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])') || die "could not read the hub's key"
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
    && on_vm "set -e; rm -rf /var/lib/devmachine-hub/config; mkdir -p /var/lib/devmachine-hub/config; \
      tar -xzf /tmp/config.tgz -C /var/lib/devmachine-hub/config" >/dev/null
}
push_config_to_hub || die "could not copy the configuration to the hub"
on_vm "set -e; printf '%s' '[Unit]
Description=Devmachine hub
After=network-online.target

[Service]
Environment=DEVMACHINE_STATE=/var/lib/devmachine-hub
Environment=DEVMACHINE_CONFIG=/var/lib/devmachine-hub/config
ExecStart=/usr/local/libexec/devmachine/devmachine hub serve --listen 127.0.0.1:$HUB_PORT
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
' > /etc/systemd/system/devmachine-hub.service; systemctl daemon-reload; systemctl enable --now devmachine-hub" \
  >"$SCENARIO_LOG_DIR/hub-service.log" || die "could not start the hub"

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
# A hub answers no unsigned call, its health included.
health_is() {
  "$NEW" hub get --hub "$HUB" /v1/health 2>/dev/null | python3 -c 'import json,sys; sys.exit(0 if json.load(sys.stdin)["version"] == sys.argv[1] else 1)' "$1"
}
wait_for "the hub to answer at $HUB as $FROM_V" health_is "$FROM_V"

"$OLD" sentinel deploy "$VM" --binary "$OLD_LINUX" >"$SCENARIO_LOG_DIR/sentinel.log" 2>&1 \
  || die "$FROM could not deploy the sentinel"
push_config_to_hub || die "could not copy the sentinel's trust to the hub"
on_vm "systemctl restart devmachine-hub" >/dev/null

for ws in alice bob; do
  "$OLD" sessions new "$ws" "work-$ws" >"$SCENARIO_LOG_DIR/session-$ws.log" 2>&1 \
    || die "$FROM could not start a session in $ws"
done

# carol has no tmux, as a workspace that only runs a service may not: her
# answer names that, and an upgrade must not read it as a sentinel that failed.
on_vm "set -e; groupadd tmux-users; usermod -aG tmux-users alice; usermod -aG tmux-users bob; \
  chgrp tmux-users /usr/bin/tmux; chmod 0750 /usr/bin/tmux" >"$SCENARIO_LOG_DIR/no-tmux.log" \
  || die "could not take tmux away from carol"

sentinel_is() {
  "$1" hub get /v1/machines 2>/dev/null | python3 -c '
import json, sys
rows = [r for r in json.load(sys.stdin)["machines"] if r["name"] == sys.argv[1]]
sys.exit(0 if rows and rows[0].get("online") and rows[0].get("sentinel_version") == sys.argv[2] else 1)' "$VM" "$2"
}
sessions_listed() {
  out=$("$1" hub get "/v1/sessions?workspace=alice&workspace=bob" 2>&1)
  case "$out" in *work-alice*work-bob* | *work-bob*work-alice*) return 0 ;; esac
  return 1
}
sessions_running() {
  on_vm "sudo -u alice tmux has-session -t work-alice && sudo -u bob tmux has-session -t work-bob"
}
check_network() {
  step=$1
  cli=$2
  want=$3
  if sentinel_is "$cli" "$want"; then pass "$step: the sentinel is online at $want"; else fail "$step: the sentinel is online at $want"; fi
  if health_is "$want"; then pass "$step: the hub answers as $want"; else fail "$step: the hub answers as $want"; fi
  if sessions_listed "$cli"; then pass "$step: both sessions are listed through the hub"; else fail "$step: both sessions are listed through the hub"; fi
  if sessions_running >/dev/null 2>&1; then pass "$step: both sessions still run"; else fail "$step: both sessions still run"; fi
}

wait_for "the $FROM sentinel to come online" sentinel_is "$OLD" "$FROM_V"
check_network "built with $FROM" "$OLD" "$FROM_V"

contains "$("$OLD" hub get "/v1/sessions?workspace=carol" 2>&1)" "tmux-missing" "carol's workspace answers that it has no tmux" || true

# ---- a new CLI against the network the last release built --------------

if sessions_listed "$NEW"; then
  pass "this build lists the sessions through a $FROM hub and sentinel"
else
  fail "this build lists the sessions through a $FROM hub and sentinel"
fi

PLAN=$("$NEW" --format json update --check --binary "$NEW_LINUX" 2>"$SCENARIO_LOG_DIR/check.err")
printf '%s\n' "$PLAN" >"$SCENARIO_LOG_DIR/check.json"
PLANNED=$(printf '%s' "$PLAN" | python3 -c '
import json, sys
m = json.load(sys.stdin)["machines"][0]
print(m["plan"], m["from"], m.get("to", ""), m["hub"], m["sentinel"])' 2>&1)
equals "$PLANNED" "upgrade $FROM_V $NEW_VERSION True True" "update --check plans the hub and sentinel upgrade" || true
check_network "after update --check" "$OLD" "$FROM_V"

DOCTOR=$("$NEW" doctor 2>&1)
printf '%s\n' "$DOCTOR" >"$SCENARIO_LOG_DIR/doctor-before.log"
contains "$DOCTOR" "\`devmachine update\` upgrades it" "doctor notes the machine on the earlier version" || true

# ---- the upgrade -------------------------------------------------------

UPDATED=$("$NEW" update --skip-cli --skip-packages --yes --binary "$NEW_LINUX" 2>&1)
printf '%s\n' "$UPDATED" >"$SCENARIO_LOG_DIR/update.log"
contains "$UPDATED" "==> upgrade $VM" "update upgrades the machine" || true
contains "$(printf '%s\n' "$UPDATED" | grep '^  network ')" "updated" "the summary says the network was upgraded" || true
check_network "after update" "$NEW" "$NEW_VERSION"
check_network "an older CLI after update" "$OLD" "$NEW_VERSION"

AGAIN=$("$NEW" update --skip-cli --skip-packages --yes --binary "$NEW_LINUX" 2>&1)
printf '%s\n' "$AGAIN" >"$SCENARIO_LOG_DIR/update-again.log"
contains "$AGAIN" "$VM (hub and sentinel): current at $NEW_VERSION" "running update again finds nothing left to do" || true
refutes "$AGAIN" "==> upgrade" "running update again changes nothing" || true

# ---- an older CLI writing what this build reads -------------------------

if "$OLD" auth add laptop --key "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGpH8aVe9i1Ng8Y5b9i7b4hm5yKMD1GSUMdcDGXcpEhJ example" \
  >"$SCENARIO_LOG_DIR/old-auth-add.log" 2>&1; then
  pass "$FROM can still add a device to auth.yml"
else
  fail "$FROM can still add a device to auth.yml"
fi
TRUSTED=$("$NEW" --format json auth list 2>&1)
contains "$TRUSTED" '"laptop"' "this build reads what $FROM wrote to auth.yml" || true
contains "$TRUSTED" "\"$VM\"" "the sentinel's trust survives $FROM's write" || true

# ---- the way back ------------------------------------------------------

ROLLED=$("$NEW" update --rollback "$VM" 2>&1)
printf '%s\n' "$ROLLED" >"$SCENARIO_LOG_DIR/rollback.log"
contains "$ROLLED" "$VM runs $FROM_V again." "update --rollback puts $FROM back" || true
check_network "after update --rollback" "$OLD" "$FROM_V"

scenario_done 32 "network-upgrade"
