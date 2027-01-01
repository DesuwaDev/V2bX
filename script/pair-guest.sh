#!/bin/sh
set -eu
test -f /desuwa-vm-root && grep -qw 'desuwa_vm=1' /proc/cmdline || exit 2
test "$(ls /sys/class/net)" = lo || exit 2
# Keep the independent client and echo server outside the service's
# cgroup. The complete executable, handshakes and all sockets opened by
# the server remain charged even across failures.
mkdir /sys/fs/cgroup/driver
echo 41943040 >/sys/fs/cgroup/driver/memory.max
echo 0 >/sys/fs/cgroup/driver/memory.swap.max
echo 30408704 >/sys/fs/cgroup/lab/memory.max
mount -t tmpfs -o size=24m tmpfs /dev/shm
cp /V2bX /dev/shm/V2bX
ln -sf /dev/shm/V2bX /V2bX
sha256sum -c /payload.sha256
used=$(head -1 /sys/fs/cgroup/lab/memory.current)
test "$used" -ge "$(stat -Lc %s /V2bX)"
echo "charged_before_start=$used"
unset GOMEMLIMIT
echo 0 >/sys/fs/cgroup/driver/cgroup.procs
if test -f /load; then
    /pair -test.v -test.run '^TestPairLoad$' -test.count=1 -test.timeout=90s >/tmp/result 2>&1 || { tail -30 /tmp/result;exit 1; }
    grep -q '^--- PASS: TestPairLoad ' /tmp/result
    grep -E 'phase=|tuic_pps|mib_s=|service_cpu_ms' /tmp/result
else
    /pair -test.v -test.run '^TestSmallPair$' -test.count=3 -test.timeout=90s >/tmp/result 2>&1 || { grep -E 'pair_test.go|FAIL|panic|rejected=' /tmp/result | tail -30;exit 1; }
    test "$(grep -c '^--- PASS: TestSmallPair ' /tmp/result)" = 3
    grep -E 'fd_recovered|VmRSS|VmHWM|^PASS' /tmp/result
fi
grep -qx 'oom 0' /sys/fs/cgroup/driver/memory.events
echo "driver_peak=$(head -1 /sys/fs/cgroup/driver/memory.peak)"
echo 0 >/sys/fs/cgroup/lab/cgroup.procs
