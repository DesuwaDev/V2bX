#!/bin/sh
set -eu
test -f /desuwa-vm-root && grep -qw 'desuwa_vm=1' /proc/cmdline || exit 2
test "$(ls /sys/class/net)" = lo || exit 2
echo 33554432 >/sys/fs/cgroup/lab/memory.max
mount -t tmpfs -o size=24m tmpfs /dev/shm
cp /V2bX /dev/shm/V2bX
ln -sf /dev/shm/V2bX /V2bX
sha256sum -c /payload.sha256
used=$(head -1 /sys/fs/cgroup/lab/memory.current)
test "$used" -ge "$(stat -Lc %s /V2bX)"
echo "charged_before_start=$used"
unset GOMEMLIMIT
/pair -test.v -test.run '^TestSmallPair$' -test.count=3 -test.timeout=90s >/tmp/result 2>&1 || { tail -30 /tmp/result;exit 1; }
test "$(grep -c '^--- PASS: TestSmallPair ' /tmp/result)" = 3
grep -E 'fd_recovered|VmRSS|VmHWM|^PASS' /tmp/result
