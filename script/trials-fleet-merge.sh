#!/bin/sh
# The fleet-merge trial (script/trials fleet-merge): three fresh Debian VMs
# with systemd on a network of their own, booted here with QEMU (KVM). nuc
# runs a fleet; chalk is asked before it starts a second one, and mini joins
# chalk's. The two coordinators notice each other, and takt fleet merge nuc
# on chalk makes one fleet of all three.
#
# $1 is the takt program for linux/amd64.
set -u
TAKT_BIN=${1:?takt binary}
ENVNAME=fleet-merge
[ -f /.dockerenv ] || [ -f /run/.containerenv ] || { echo "trial: not in a container; refusing" >&2; exit 2; }
W=$(mktemp -d)
rec() { printf 'TRIAL|%s|%s|%s|%s|%s\n' "$ENVNAME" "$1" "$2" 0 "$3"; }
[ -w /dev/kvm ] || { rec vm-accel FAIL "no usable /dev/kvm in this job"; exit 0; }
port() { case $1 in nuc) echo 2221 ;; chalk) echo 2222 ;; mini) echo 2223 ;; esac; }
ssh-keygen -q -t ed25519 -N '' -f "$W/key"
SSHOPTS="-i $W/key -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=5 -o BatchMode=yes"
on() { h=$1; shift; ssh $SSHOPTS -p "$(port "$h")" ann@127.0.0.1 "$*" 2>&1 </dev/null; }
# step NAME MACHINE COMMAND: runs it there, records it; expect checks its output.
OUT=""
step() {
  name=$1 h=$2; shift 2
  echo "== $name ($h): $*"
  OUT=$(on "$h" "$*"); rc=$?
  printf '%s\n' "$OUT" | sed 's/^/    | /'
  if [ "$rc" -eq 0 ]; then rec "$name" ok ""; else rec "$name" FAIL "exit $rc"; fi
}
expect() { case $OUT in *"$2"*) rec "$1" ok "" ;; *) rec "$1" FAIL "expected '$2'" ;; esac; }
waitfor() { n=$1; shift; while [ "$n" -gt 0 ]; do "$@" >/dev/null 2>&1 && return 0; sleep 1; n=$((n - 1)); done; return 1; }
check() { what=$1 t=$2; shift 2; if waitfor "$t" "$@"; then rec "$what" ok ""; else rec "$what" FAIL "not within ${t}s"; fi; }
online() { machine "$1" "$2" 'm.get("online")'; }
# machine ON NAME EXPR: ON's status has the machine NAME, and EXPR holds of it.
machine() { on "$1" "takt status --json" | python3 -c 'import json, sys
ms = [m for m in json.load(sys.stdin)["machines"] if m["name"] == sys.argv[1]]
sys.exit(not (ms and eval(sys.argv[2], {"m": ms[0]})))' "$2" "$3"; }

curl -fsSL -o "$W/base.qcow2" https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-amd64.qcow2 ||
  { rec vm-image FAIL "couldn't download Debian's cloud image"; exit 0; }
i=0
for h in nuc chalk mini; do
  i=$((i + 1)); d=$W/$h; mkdir "$d"
  qemu-img create -q -f qcow2 -F qcow2 -b "$W/base.qcow2" "$d/disk.qcow2" 10G
  cat >"$d/user-data" <<EOF
#cloud-config
hostname: $h
users:
  - name: ann
    sudo: ALL=(ALL) NOPASSWD:ALL
    shell: /bin/bash
    ssh_authorized_keys: ["$(cat "$W/key.pub")"]
runcmd:
  - ip route add 224.0.0.0/4 dev lan
EOF
  printf 'instance-id: %s\nlocal-hostname: %s\n' "$h" "$h" >"$d/meta-data"
  cat >"$d/network-config" <<EOF
version: 2
ethernets:
  wan: {match: {macaddress: "52:54:00:00:01:0$i"}, set-name: wan, dhcp4: true}
  lan: {match: {macaddress: "52:54:00:00:02:0$i"}, set-name: lan, addresses: [10.9.0.$i/24]}
EOF
  genisoimage -quiet -output "$d/seed.iso" -volid cidata -joliet -rock "$d/user-data" "$d/meta-data" "$d/network-config"
  qemu-system-x86_64 -machine q35,accel=kvm -cpu max -smp 2 -m 2048 -display none -serial "file:$d/serial.log" -monitor none \
    -drive "file=$d/disk.qcow2,if=virtio" -drive "file=$d/seed.iso,if=virtio,media=cdrom" \
    -netdev "user,id=w,hostfwd=tcp:127.0.0.1:$(port "$h")-:22" -device "virtio-net-pci,netdev=w,mac=52:54:00:00:01:0$i" \
    -netdev "socket,id=l,mcast=230.0.0.1:7999,localaddr=127.0.0.1" -device "virtio-net-pci,netdev=l,mac=52:54:00:00:02:0$i" \
    -daemonize -pidfile "$d/pid"
done
for h in nuc chalk mini; do
  if waitfor 120 on "$h" true && on "$h" 'cloud-init status --wait' >/dev/null; then rec "vm-$h" ok ""; else
    rec "vm-$h" FAIL "no ssh"; tail -30 "$W/$h/serial.log"; exit 0
  fi
  scp -q $SSHOPTS -P "$(port "$h")" "$TAKT_BIN" ann@127.0.0.1:/tmp/takt
  on "$h" 'sudo install -m 755 /tmp/takt /usr/local/bin/takt'
done
step lan mini 'ping -c1 -W2 10.9.0.1 && ip route get 224.0.0.251'

# A first fleet starts without a question; a second one doesn't.
step first-fleet nuc 'takt install-wizard --coordinator --yes'
check first-fleet-online 60 online nuc nuc
OUT=$(on chalk 'takt install-wizard --coordinator --yes'); echo "$OUT"
expect second-fleet-warned "There is a fleet here already, on nuc"
expect second-fleet-refused "--separate"
OUT=$(on chalk 'takt setup'); echo "$OUT"
expect setup-refused "--separate"
step second-fleet-nothing-changed chalk '! systemctl cat takt.service 2>/dev/null && ! test -e /etc/takt/system.json'
step second-fleet chalk 'sudo mkdir -p /srv/takt-cache && takt setup --separate --cache /srv/takt-cache'
check second-fleet-online 60 online chalk chalk

# air joins chalk's, then goes for good (mini plays it first).
(on mini 'takt install-wizard --fleet chalk --name air --yes' >"$W/air.log") &
waitfor 60 grep -q 'takt approve' "$W/air.log"
step approve-air chalk "takt approve $(sed -n 's/.*takt approve \([A-Z0-9-]*\).*/\1/p' "$W/air.log" | head -1)"
check air-in-chalks-fleet 90 online chalk air
wait
on mini 'sudo systemctl disable --now takt-worker.service; sudo rm -rf /etc/takt /var/lib/takt /etc/systemd/system/takt-worker.service; sudo systemctl daemon-reload' >/dev/null 2>&1

# mini joins chalk's.
(on mini 'takt install-wizard --fleet chalk --yes' >"$W/mini.log") &
waitfor 60 grep -q 'takt approve' "$W/mini.log"
step approve-mini chalk "takt approve $(sed -n 's/.*takt approve \([A-Z0-9-]*\).*/\1/p' "$W/mini.log" | head -1)"
check mini-in-chalks-fleet 90 online chalk mini
wait
step mini-runs-no-jobs chalk 'takt machine set mini --jobs off'

# They notice each other (a coordinator looks soon after it starts).
on nuc 'sudo systemctl restart takt.service' >/dev/null
says() { on nuc 'takt status' | grep -q "$1"; }
check notice 60 says 'chalk runs a fleet of its own'
step status nuc 'takt status'

# Not while it has jobs.
on chalk 'mkdir -p ~/proj && cd ~/proj && takt run --detach --here --name "a server" -- sleep 600' | tee "$W/job"
JOB=$(awk '$1 ~ /^[0-9]+-[0-9]+-[0-9a-f]+$/ { print $1; exit }' "$W/job")
OUT=$(on chalk 'takt fleet merge nuc --yes'); echo "$OUT"
expect merge-waits-for-jobs "unfinished jobs"
step cancel chalk "takt cancel $JOB"

# Denied, chalk goes on as before.
merge() {
  (on chalk 'takt fleet merge nuc --yes' >"$W/merge.log") &
  waitfor 60 grep -q 'takt approve' "$W/merge.log"
  CODE=$(sed -n 's/.*takt approve \([A-Z0-9-]*\).*/\1/p' "$W/merge.log" | head -1)
}
merge
step deny nuc "takt deny $CODE"
wait; cat "$W/merge.log"
step denied-goes-on chalk 'mkdir -p ~/proj && cd ~/proj && takt run --here --name "after the denial" -- echo still-a-fleet'
expect denied-job-ran still-a-fleet

step images-there chalk 'sudo test -d /srv/takt-cache/registry'
merge
step asks nuc 'takt approve'
expect asks-with-mini "with mini"
step approve nuc "takt approve $CODE"
wait; cat "$W/merge.log"
OUT=$(cat "$W/merge.log")
expect merged "chalk is a worker of nuc's fleet now"
expect mini-moved "mini moved to nuc's fleet"
expect air-not-moved "not in nuc's fleet: air"
check chalk-online 60 online nuc chalk
check mini-online 60 online nuc mini
step merged-status nuc 'takt status'
step no-coordinator-left chalk '! systemctl cat takt.service 2>/dev/null; systemctl is-active takt-worker.service'
expect worker-active active
step cache-kept chalk 'grep cache /etc/takt/system.json'
expect cache-kept-there /srv/takt-cache
step old-images-gone chalk '! sudo test -e /srv/takt-cache/registry'
step cli-uses-the-merged-fleet chalk 'mkdir -p ~/proj && cd ~/proj && takt status && takt run --here --name "after the merge" -- sh -c "echo as-\$(id -un)"'
expect job-runs-there as-ann
check mini-still-runs-no-jobs 10 machine nuc mini 'not m.get("paused_since", "0001").startswith("0001")'
step chalk-reboots chalk 'sudo systemctl reboot; true'
waitfor 60 machine nuc chalk 'not m.get("online")'
check chalk-back-as-worker 120 online nuc chalk
step still-no-coordinator chalk '! systemctl is-active takt.service'
if says 'chalk runs a fleet of its own'; then rec notice-gone FAIL "still mentions chalk's fleet"; else rec notice-gone ok ""; fi
for h in nuc chalk mini; do kill "$(cat "$W/$h/pid")"; done
