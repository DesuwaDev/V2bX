#!/bin/sh
# Disposable KVM only. The client runs outside the service limit. Count the entire ELF.
set -eu
test -f /desuwa-vm-root && grep -qw 'desuwa_vm=1' /proc/cmdline || exit 2
test "$(ls /sys/class/net)" = lo || exit 2
unset GOMEMLIMIT GOMAXPROCS
mount -t tmpfs -o size=45m tmpfs /dev/shm
sed '/"memory_mb":/d; /"protocol":/a\      "udp": true, "max_udp_streams": 64,' /fixture >/tmp/cfg
mkdir -m 0700 /tmp/ctrl
for what in oldcore oldnode core node; do
    test -x "/$what" || continue
    group=/sys/fs/cgroup/$what
    mkdir "$group"
    limit=67108864
    if test -e /tiny; then limit=30408704; fi
    echo "$limit" >"$group/memory.max"
    echo 0 >"$group/memory.swap.max"
    echo 64 >"$group/pids.max"
    echo "case=$what limit=$limit"
    trap 'tail -10 /tmp/server; grep oom "$group/memory.events"; tail -5 /tmp/udp || :' EXIT
    (
        echo 0 >"$group/cgroup.procs"
        cp "/$what" /dev/shm/service
        exec /dev/shm/service run -c /tmp/cfg --reload-dir /tmp/ctrl
    ) >/tmp/server 2>&1 &
    pid=$!
    "/$what" ready --pid "$pid" --wait 6s --reload-dir /tmp/ctrl
    snap() {
        echo "stage=$1 current=$(head -1 "$group/memory.current") peak=$(head -1 "$group/memory.peak")"
        awk '/^VmHWM:|^VmRSS:|^RssAnon:|^RssFile:|^RssShmem:/{printf "%s%s ",$1,$2} END {print ""}' "/proc/$pid/status"
        awk '$1~/^(anon|shmem|file|kernel|sock)$/ {printf "%s=%d ",$1,$2} END {print ""}' "$group/memory.stat"
    }
    snap ready
    for n in 1 2 3; do LOOPCHECK_BENCH=1 /loopcheck "$pid" 16; done
    snap tcp
    mkfifo /tmp/ack
    exec 3<>/tmp/ack
    LOOPCHECK_UDP=1 /loopcheck "$pid" 64 <&3 >/tmp/udp 2>&1 &
    client=$!
    for i in $(seq 1 120); do
        if grep -q 'udp_limit=64 rejected_extra=1' /tmp/udp; then break; fi
        kill -0 "$client"
        sleep 0.05
    done
    grep 'udp_limit=64 rejected_extra=1' /tmp/udp
    snap associations
    "/$what" reload --reload-dir /tmp/ctrl
    printf x >&3
    wait "$client"
    grep 'survived_reload=64 largest=65507' /tmp/udp
    exec 3>&-
    rm /tmp/ack
    snap largeUDP
    for i in $(seq 1 24); do "/$what" reload --reload-dir /tmp/ctrl; done
    test "$(grep -c 'ready, protocol=' /tmp/server)" = 26
    /loopcheck "$pid" 16
    snap churn
    if test -f /burst; then
        # Run a normal wave, then oversubscribe the fixture's 96-session
        # ceiling. Each independent driver stops at its first refusal.
        /loopcheck "$pid" 48
        LOOPCHECK_SECONDS=12 /loopcheck "$pid" 2 >/tmp/stable 2>&1 &
        stable=$!
        sleep 1
        for wave in 1 2 3; do
            clients=""
            for n in 1 2 3 4; do
                /loopcheck "$pid" 64 >"/tmp/wave.$n" 2>&1 &
                clients="$clients $!"
            done
            n=0
            for client in $clients; do
                n=$((n+1))
                if ! wait "$client"; then
                    grep -Eq 'reset by peer|EOF|broken pipe' "/tmp/wave.$n" || { tail "/tmp/wave.$n"; exit 1; }
                fi
            done
            kill -0 "$stable"
            kill -USR1 "$pid"
            sleep 0.3
            snap "wave$wave"
        done
        grep -E 'rejected=[1-9][0-9]* ' /tmp/server | tail -1 >/tmp/rejections
        test -s /tmp/rejections
        cat /tmp/rejections
        /loopcheck "$pid" 8
        wait "$stable" || { tail /tmp/stable; exit 1; }
        grep 'streams=2 delivered_each_way=786432 ' /tmp/stable
        echo "burst recovery verified"
    fi
    if test -f /pressure; then
        # Inject tmpfs pressure into this child only. The traffic generator
        # stays in the VM's lab group, just like an external client.
        LOOPCHECK_SECONDS=6 /loopcheck "$pid" 2 >/tmp/held 2>&1 &
        held=$!
        sleep 1
        free=$((limit-$(head -1 "$group/memory.current")))
        pages=$(((free-1900544)/4096))
        test "$pages" -gt 0
        (echo 0 >"$group/cgroup.procs"; exec dd if=/dev/zero of=/dev/shm/fill bs=4096 count="$pages") 2>/dev/null
        sleep 0.2
        if /loopcheck "$pid" 1 >/tmp/denied 2>&1; then echo "accepted during pressure"; exit 1; fi
        grep -Eq 'reset by peer|EOF|broken pipe' /tmp/denied || { tail /tmp/denied;exit 1; }
        kill -0 "$held"
        snap pressure
        rm /dev/shm/fill
        sleep 0.25
        /loopcheck "$pid" 4
        wait "$held" || { tail /tmp/held;exit 1; }
        grep 'streams=2 delivered_each_way=393216 ' /tmp/held
        echo "pressure rejected new work, kept existing sessions and recovered"
    fi
    kill -TERM "$pid"
    wait "$pid"
    grep -qx 'oom 0' "$group/memory.events"
    grep -qx 'oom_kill 0' "$group/memory.events"
    echo "passed=$what"
    trap - EXIT
    rm /dev/shm/service
    rmdir "$group"
done
