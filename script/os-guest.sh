#!/bin/sh
set -eu
test -f /desuwa-vm-root && grep -qw 'desuwa_vm=1' /proc/cmdline || exit 2
test "$(ls /sys/class/net)" = lo || exit 2
root=/tmp/lxc-case/rootfs
mkdir -p "$root"
tar -xf /alpine.tar -C "$root"
mkdir -p "$root/dev" "$root/proc" "$root/run" "$root/sys/fs/cgroup" "$root/pkg" "$root/packages"
for file in /pkg/* /packages/* /loopcheck /desuwa-vm-root /inside.sh /tini; do ln "$file" "$root$file"; done
rm -f "$root/etc/issue"
echo 67108864 >/sys/fs/cgroup/lab/memory.max
if test -x /lxc-start; then
    mkdir -p /tmp/containers/desuwa /tmp/rootfs-mount /etc/lxc /run/lock
    echo 0 >/sys/fs/cgroup/cgroup.procs
    echo '+pids +memory' >/sys/fs/cgroup/lab/cgroup.subtree_control
    sed 's|^lxc.init.cmd = .*|lxc.init.cmd = /tini -s -- /bin/sh -eu /inside.sh|' /config >/tmp/containers/desuwa/config
    printf '%s\n' 'lxc.cgroup.dir = lab' 'lxc.cgroup2.memory.max = 67108864' 'lxc.cgroup2.memory.swap.max = 0' 'lxc.prlimit.nofile = 1024:1024' 'lxc.mount.entry = /dev/urandom dev/urandom none bind,create=file 0 0' >>/tmp/containers/desuwa/config
    if test -f /idmap; then
        echo 'LXC user namespace 0..65535 mapped to 100000..165535'
        printf '%s\n' 'lxc.idmap = u 0 100000 65536' 'lxc.idmap = g 0 100000 65536' >>/tmp/containers/desuwa/config
        # All files are guest RAM. No host bind mount or production UID is touched.
        touch "$root/idmap"
        if test -f /soak; then touch "$root/soak"; fi
        chown -Rh 100000:100000 "$root"
        chmod 755 /tmp/lxc-case
    fi
    ln -s /proc/self/mounts /etc/mtab
    /lxc-start -n desuwa -P /tmp/containers -F -l info -o /tmp/lxc.log || { tail -20 /tmp/lxc.log; tail -35 "$root/result"; exit 1; }
    echo 'nested LXC stopped'
else
    mount --bind /dev "$root/dev"
    mount --bind /proc "$root/proc"
    mount --bind /sys/fs/cgroup/lab "$root/sys/fs/cgroup"
    /tini -s -- chroot "$root" /bin/sh -eu /inside.sh || { tail -40 "$root/result"; exit 1; }
fi
head -1 "$root/result"
tail -32 "$root/result"
grep -qx 'V2bX lifecycle OK' "$root/result"
test "$(head -1 /sys/fs/cgroup/lab/memory.peak)" -gt 8388608
