#!/bin/sh
set -eu
test -f /desuwa-vm-root && test -f /etc/alpine-release || exit 2
exec >/result 2>&1
unset GOMAXPROCS
if test -f /idmap; then grep -Eq "^[ ]*0[ ]+100000[ ]+65536" /proc/self/uid_map; fi
echo "Alpine $(head -1 /etc/alpine-release) nofile=$(ulimit -n)"
test ! -e /etc/issue
bin=/usr/local/V2bX/V2bX
cfg=/etc/V2bX/config.json
if [ -f /pkg/release.zip ]; then
    unzip -q /pkg/release.zip -d /pkg
    # Simulate an extractor that discards the Unix executable bit.
    chmod 600 /pkg/V2bX
    apk --repositories-file /dev/null --no-network add --force-non-repository /packages/*.apk
    mkdir -p /etc/runlevels/lab
    openrc lab
    sh /pkg/deploy.sh
    cmp "$bin" /pkg/V2bX
    cmp "$cfg" /pkg/config.json
    test "$(stat -c %a "$cfg")" = 600
    V2BX_TOKEN=lab-fixture "$bin" check -c "$cfg"
    test ! -f /etc/V2bX/geosite.dat
    # Simulate a downloaded upgrade in a RAM-backed filesystem.
    test ! -e /pkg/geosite.dat && test ! -e /pkg/geoip.dat || exit 1
    rm /pkg/V2bX
    cp /pkg/release.zip /tmp/download.zip
    cp /pkg/valid.json "$cfg"
    echo 'V2BX_TOKEN=lab-fixture' >/etc/conf.d/V2bX
    V2bX start
    pid=$(pidof V2bX)
    tr '\000' '\n' <"/proc/$pid/environ" | grep -qx 'V2BX_TOKEN=lab-fixture'
    /loopcheck "$pid" 8
    sh /pkg/deploy.sh --zip /tmp/download.zip
    next=$(pidof V2bX)
    test "$next" != "$pid"
    cmp /pkg/valid.json "$cfg"
    tr '\000' '\n' <"/proc/$next/environ" | grep -qx 'V2BX_TOKEN=lab-fixture'
    /loopcheck "$next" 8
    V2bX stop
    echo 'archive and OpenRC token verified'
    echo 'V2bX lifecycle OK'
    exit 0
fi
# Minimal Alpine without OpenRC, systemd, bash or a running init system.
sh /pkg/deploy.sh
cmp "$cfg" /pkg/config.json
if "$bin" start; then exit 1; fi
"$bin" server -c "$cfg" >/tmp/foreground 2>&1 &
pid=$!
sleep 0.6
/loopcheck "$pid" 4
kill -TERM "$pid"
wait "$pid"
apk --repositories-file /dev/null --no-network verify /packages/*.apk
apk --repositories-file /dev/null --no-network add --force-non-repository /packages/*.apk
mkdir -p /etc/runlevels/lab
openrc lab
sh /pkg/deploy.sh
rc-update show | grep V2bX
cp "$cfg" /tmp/saved
printf '{bad' >"$cfg"
if "$bin" start; then exit 1; fi
test ! -e /run/V2bX.supervisor.pid
cp /tmp/saved "$cfg"
"$bin" server -c "$cfg" >/tmp/conflict 2>&1 &
other=$!
sleep 0.5
if "$bin" start; then echo 'accepted port conflict'; exit 1; fi
test ! -e /run/V2bX.supervisor.pid
grep -qi 'address already in use' /var/log/V2bX.log
kill -TERM "$other"
wait "$other"
"$bin" start
"$bin" status
rc-service V2bX ready
pid=$(pidof V2bX)
test "$pid" -gt 1
test "$(stat -c %a /run/V2bX)" = 700
test "$(stat -c %a /var/log/V2bX.log)" = 600
LOOPCHECK_SECONDS=6 /loopcheck "$pid" 6 >/tmp/client 2>&1 &
client=$!
sleep 0.5
printf '{bad' >"$cfg"
if rc-service V2bX reload; then exit 1; fi
if sh /pkg/deploy.sh; then exit 1; fi
test "$pid" = "$(pidof V2bX)"
cp /tmp/saved "$cfg"
rc-service V2bX reload
wait "$client" || { tail /tmp/client; exit 1; }
tail -1 /tmp/client
grep -Eq 'sessions=[0-9]+ streams=[0-9]+ rejected=[0-9]+' /var/log/V2bX.log
test "$pid" = "$(pidof V2bX)"
kill -KILL "$pid"
for i in $(seq 1 100); do
    new=$(pidof V2bX || :)
    if [ -n "$new" ] && [ "$new" != "$pid" ]; then break; fi
    sleep 0.1
done
test -n "$new" && test "$pid" != "$new"
rc-service V2bX ready
/loopcheck "$new" 8
"$bin" restart
rc-service V2bX ready
test "$new" != "$(pidof V2bX)"
# Simulate a candidate whose service definition fails after preflight.
cp /pkg/V2bX.openrc /tmp/original-unit
printf '\nstart_pre() { return 1; }\n' >>/pkg/V2bX.openrc
if sh /pkg/deploy.sh; then echo "false positive after rejected upgrade"; exit 1; fi
cmp /etc/init.d/V2bX /tmp/original-unit
"$bin" status
/loopcheck "$(pidof V2bX)" 4
echo 'rollback restored previous service and traffic'
cp /tmp/original-unit /pkg/V2bX.openrc
sh /pkg/deploy.sh
"$bin" status
cmp /tmp/saved "$cfg"
if test -e /soak; then
    # The OpenRC service is still running in a user-mapped LXC.
    pid=$(pidof V2bX)
    LOOPCHECK_SECONDS=90 /loopcheck "$pid" 16 >/tmp/long 2>&1 &
    long=$!
    sleep 1
    if test -r /sys/fs/cgroup/memory.max; then echo "memory controller visible"; else echo "no memory.max at cgroup root"; fi
    grep 'memory_limit_bytes=' /var/log/V2bX.log | tail -1
    before=$(ls "/proc/$pid/fd" | wc -l)
    cycles=0
    for i in $(seq 1 24); do
        kill -0 "$long"
        printf '{bad' >/tmp/candidate
        mv /tmp/candidate "$cfg"
        if "$bin" reload >/tmp/bad 2>&1; then echo "invalid accepted"; exit 1; fi
        cp /tmp/saved /tmp/candidate
        mv /tmp/candidate "$cfg"
        "$bin" reload
        /loopcheck "$pid" 8 >/tmp/new 2>&1
        grep -q 'delivered_each_way=16777216 ' /tmp/new
        test "$(pidof V2bX)" = "$pid"
        sleep 2
        cycles=$((cycles+1))
        after=$(ls "/proc/$pid/fd" | wc -l)
        test "$after" -le $((before+2)) || { echo "fd growth $before -> $after"; exit 1; }
    done
    wait "$long" || { tail /tmp/long; exit 1; }
    grep 'streams=16 delivered_each_way=47185920 ' /tmp/long
    echo "persistent=16 cycles=$cycles baseline_fds=$before final_fds=$after"
    grep -E 'VmHWM|VmRSS|Threads' "/proc/$pid/status"
fi
"$bin" stop
test ! -e /run/V2bX/reload.sock
test ! -e /run/V2bX.supervisor.pid
if pidof V2bX; then exit 1; fi
echo 'V2bX lifecycle OK'
