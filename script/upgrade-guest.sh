#!/bin/sh
# Check the staging peak for two distinct ELF images in a disposable VM.
set -eu
test -f /desuwa-vm-root && grep -qw 'desuwa_vm=1' /proc/cmdline || exit 2
test "$(ls /sys/class/net)" = lo || exit 2
group=/sys/fs/cgroup/lab
echo 30408704 >"$group/memory.max"
mkdir -p /usr/local
mount -t tmpfs -o size=48m tmpfs /usr/local
bin=/usr/local/V2bX/V2bX
mv /pkg/old /pkg/V2bX
sh /pkg/deploy.sh
cmp /pkg/V2bX "$bin"
mv /pkg/V2bX /pkg/old
mv /pkg/new /pkg/V2bX
if cmp -s /pkg/old /pkg/V2bX; then exit 2; fi
"$bin" server -c /etc/V2bX/config.json >/tmp/service 2>&1 &
pid=$!
sleep 0.7
/loopcheck "$pid" 4
if sh /pkg/deploy.sh >/tmp/denied 2>&1; then exit 1; fi
cat /tmp/denied
grep -q 'insufficient RAM' /tmp/denied
cmp /pkg/old "$bin"
/loopcheck "$pid" 4
kill -TERM "$pid"
wait "$pid"
echo "safe refusal at 29 MiB, peak=$(head -1 "$group/memory.peak")"
echo 67108864 >"$group/memory.max"
sh /pkg/deploy.sh
cmp /pkg/V2bX "$bin"
cmp /pkg/config.json /etc/V2bX/config.json
"$bin" server -c /etc/V2bX/config.json >/tmp/service 2>&1 &
pid=$!
sleep 0.7
/loopcheck "$pid" 4
kill -TERM "$pid"
wait "$pid"
echo "cross-version upgrade verified at 64 MiB"
