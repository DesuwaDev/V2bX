#!/bin/sh
set -eu
test -f /desuwa-vm-root && grep -qw 'desuwa_vm=1' /proc/cmdline || exit 2
test "$1" = run && test "$2" = -c && test "$4" = -reload-dir || exit 2
echo 0 >/sys/fs/cgroup/lab/cgroup.procs
grep -qx '0::/lab' /proc/self/cgroup
exec /dev/shm/V2bX run -c "$3" --reload-dir "$5"
