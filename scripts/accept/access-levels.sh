#!/usr/bin/env bash
# The access-level acceptance proof: a server where devmachine gets one
# account and a password is added as "this account only". The key lands in
# that account and nothing else on the system changes; commands work inside
# the account; every administrator's job is refused with the way out; and the
# level goes up and down again without adding the machine twice.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
source "$ROOT/scripts/accept/common.sh"

if [ -z "${ACCEPT_RUN_DIR:-}" ]; then
  make_run_dir >/dev/null
  ACCEPT_OWNS_RUN_DIR=1
else
  ACCEPT_OWNS_RUN_DIR=0
fi

VM="devmachine-accept-${ACCEPT_RUN_ID:?ACCEPT_RUN_ID is required}-access"
require_accept_vm "$VM" || exit 1

SCENARIO_DIR=$(mktemp -d "$ACCEPT_RUN_DIR/access.XXXXXX")
DEVMACHINE_CONFIG=$(mktemp -d "$SCENARIO_DIR/config.XXXXXX")
SCENARIO_LOG_DIR="$SCENARIO_DIR/logs"
mkdir -p "$SCENARIO_LOG_DIR"
export DEVMACHINE_CONFIG

cleanup_access() {
  destroy_accept_vm "$VM" || true
  rm -rf "$SCENARIO_DIR"
  if [ "$ACCEPT_OWNS_RUN_DIR" -eq 1 ]; then
    rm -rf "$ACCEPT_RUN_DIR"
  fi
}
trap cleanup_access EXIT INT TERM

die() {
  echo "$1" >&2
  exit 1
}

if [ -z "${DEVMACHINE_ACCEPT_BIN:-}" ] || [ ! -x "$DEVMACHINE_ACCEPT_BIN" ]; then
  die "DEVMACHINE_ACCEPT_BIN must name the local acceptance CLI"
fi
DM="$DEVMACHINE_ACCEPT_BIN"

as_root() {
  "$DM" run --machine "$VM" -- "$1" 2>&1
}

accept_create_local "$VM" \
  >"$SCENARIO_LOG_DIR/create.log" 2>&1 || die "could not create $VM"
CLOUD_INIT=$(limactl shell "$VM" -- cloud-init status --wait 2>&1 || true)
printf '%s\n' "$CLOUD_INIT" > "$SCENARIO_LOG_DIR/cloud-init.log"
case "$CLOUD_INIT" in
  *"status: done"*) ;;
  *) die "$VM did not finish cloud-init: $CLOUD_INIT" ;;
esac

PORT=$(limactl list --format '{{.SSHLocalPort}}' "$VM")
[ -n "$PORT" ] || die "$VM never received an SSH port"
printf '%s\n' "$VM" "127.0.0.1" "root" "$PORT" "example.com" "y" "1" "devmachine" \
  | "$DM" setup --no-essentials --no-aliases >"$SCENARIO_LOG_DIR/setup.log" 2>&1 \
  || die "could not set up $VM"

# The client's side of the deal: an account with a password and no sudo,
# which may log in with that password once.
TENANT_PASSWORD="tenant-$(date +%s)-pw"
as_root "id tenant >/dev/null 2>&1 || useradd -m -s /bin/bash tenant; echo 'tenant:$TENANT_PASSWORD' | chpasswd" \
  >"$SCENARIO_LOG_DIR/tenant.log" || die "could not create the tenant account"
"$DM" machines password-login "$VM" --keep tenant --yes >"$SCENARIO_LOG_DIR/password-login.log" 2>&1 \
  || die "could not let tenant log in with a password"
SSHD_BEFORE=$(as_root "sshd -T -C user=root,host=x,addr=127.0.0.1 | grep -i '^passwordauthentication'; sshd -T -C user=tenant,host=x,addr=127.0.0.1 | grep -i '^passwordauthentication'")

accept_reset
echo "access levels"

FINGERPRINT=$("$DM" machines scan --address 127.0.0.1 --port "$PORT" 2>/dev/null | grep -o 'SHA256:[A-Za-z0-9+/=]*' | head -n 1)
[ -n "$FINGERPRINT" ] || die "could not read the host key"

ADD=$(printf '%s\n' "$TENANT_PASSWORD" | "$DM" machines add --name client --address 127.0.0.1 --port "$PORT" \
  --fingerprint "$FINGERPRINT" --user tenant --access account --password-stdin --no-aliases 2>&1)
ADD_RC=$?
printf '%s\n' "$ADD" > "$SCENARIO_LOG_DIR/add.log"
equals "$ADD_RC" "0" "machines add --access account succeeds with the account's password" || show_got "$ADD"
contains "$ADD" "password login and Ansible are left as they are" "add says it leaves the system alone"
contains "$("$DM" machines list 2>&1)" "client (account only)" "machines list marks the level"
contains "$("$DM" --format json machines list 2>&1)" '"access": "account"' "the JSON carries the level"
contains "$("$DM" workspaces list 2>&1)" "tenant" "the account became a workspace"

SSHD_AFTER=$(as_root "sshd -T -C user=root,host=x,addr=127.0.0.1 | grep -i '^passwordauthentication'; sshd -T -C user=tenant,host=x,addr=127.0.0.1 | grep -i '^passwordauthentication'")
equals "$SSHD_AFTER" "$SSHD_BEFORE" "the SSH server's password rules are as they were"
contains "$(as_root "cat /home/tenant/.ssh/authorized_keys")" "devmachine" "the key is in the tenant's authorized_keys"

equals "$("$DM" run --workspace tenant -- "id -un" 2>&1)" "tenant" "run --workspace runs inside the account"

RUN=$("$DM" run --machine client -- "id -un" 2>&1)
contains "$RUN" "machines elevate client" "run without a workspace is refused with the way out"
contains "$RUN" "name one of its workspaces (tenant)" "the refusal names the workspace to use"
SYNC=$("$DM" sync --machine client --yes 2>&1)
contains "$SYNC" "cannot sync it" "sync is refused"
EXPOSE=$("$DM" expose add tenant 3000 --host app.example.com --yes 2>&1)
contains "$EXPOSE" "--via <machine>" "expose add is refused and offers --via"
NEW=$("$DM" workspaces new bob --machine client --yes 2>&1)
contains "$NEW" "cannot create a workspace" "workspaces new is refused"
refutes "$("$DM" workspaces list 2>&1)" "bob" "the refused workspace was not written"

DOCTOR=$("$DM" doctor --machine client 2>&1)
DOCTOR_RC=$?
equals "$DOCTOR_RC" "0" "doctor passes on the account" || show_got "$DOCTOR"
contains "$DOCTOR" "answers as tenant" "doctor checks the account answers"

# The client grants administrator access later: root trusts the machine's key.
CLIENT_KEY="$DEVMACHINE_CONFIG/keys/client.pub"
[ -f "$CLIENT_KEY" ] || die "client has no key of its own at $CLIENT_KEY"
as_root "install -d -m 700 /root/.ssh && echo '$(cat "$CLIENT_KEY")' >> /root/.ssh/authorized_keys" \
  >"$SCENARIO_LOG_DIR/grant.log" || die "could not let root trust client's key"
ELEVATE=$("$DM" machines elevate client 2>&1 </dev/null)
ELEVATE_RC=$?
printf '%s\n' "$ELEVATE" > "$SCENARIO_LOG_DIR/elevate.log"
equals "$ELEVATE_RC" "0" "machines elevate raises the level" || show_got "$ELEVATE"
refutes "$("$DM" machines list 2>&1)" "(account only)" "after elevate the marker is gone"
equals "$("$DM" run --machine client -- "id -un" 2>&1)" "root" "after elevate run reaches the administrator"

RESTRICT=$("$DM" machines restrict client --user tenant 2>&1)
RESTRICT_RC=$?
equals "$RESTRICT_RC" "0" "machines restrict lowers it again" || show_got "$RESTRICT"
contains "$("$DM" run --machine client -- "id -un" 2>&1)" "machines elevate client" "after restrict the refusal is back"
equals "$("$DM" run --workspace tenant -- "id -un" 2>&1)" "tenant" "after restrict the workspace still works"

scenario_done 22 "access levels"
