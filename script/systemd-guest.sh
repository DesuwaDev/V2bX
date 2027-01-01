test -f /desuwa-vm-root && grep -qw 'desuwa_vm=1' /proc/cmdline || exit 2
test "$(ls /sys/class/net)" = lo || exit 2
test "$(head -1 /proc/1/comm)" = systemd || exit 2
test -x /loopcheck && test -f /valid.json || exit 2
export PATH=/usr/bin:/bin:/sbin SYSTEMD_COLORS=0 SYSTEMD_PAGER=cat
finish() {
    result=$?
    if test "$result" != 0; then
        systemctl --no-pager show V2bX.service -p Result -p SubState -p ExecMainStatus -p ExecStartPre -p ExecStart -p ExecStartPost || :
        if test -e /run/service.log; then tail -22 /run/service.log; fi
    fi
    echo "guest exit=$result"
    /bin/busybox poweroff -f
}
trap finish EXIT
cmd() { systemctl "$1" V2bX.service; }
mainpid() { systemctl show -p MainPID --value V2bX.service; }
cfg=/etc/V2bX/config.json
# A valid configuration unable to bind must not be reported as started.
/usr/local/V2bX/V2bX run -c /valid.json >/tmp/conflict.log 2>&1 &
owner=$!
for i in $(seq 1 50); do
    if grep -q 'ready, protocol=' /tmp/conflict.log; then break; fi
    sleep 0.1
done
grep -q 'ready, protocol=' /tmp/conflict.log
if cmd start; then echo "false positive startup"; exit 1; fi
grep -qi 'address already in use' /run/service.log
cmd stop
kill -TERM "$owner"
wait "$owner"
echo 'bind failure rejected'
cmd start
pid=$(mainpid)
test "$pid" -gt 1
test "$(awk '/^Uid:/ {print $2}' /proc/"$pid"/status)" = 0
test "$(stat -c %a /run/V2bX)" = 700 && test -S /run/V2bX/reload.sock
test -x /usr/local/V2bX/V2bX
group=/sys/fs/cgroup$(systemctl show -p ControlGroup --value V2bX.service)
test "$(head -1 "$group/memory.max")" = 67108864
LOOPCHECK_SECONDS=8 /loopcheck "$pid" 8 >/tmp/client 2>&1 &
client=$!
sleep 1
kill -0 "$client"
sed s/18443/18444/ /valid.json >/etc/V2bX/next
mv /etc/V2bX/next "$cfg"
if cmd reload; then echo "unexpected incompatible reload"; exit 1; fi
cp /valid.json "$cfg"
grep -q 'reload rejected: .*restart required' /run/service.log
cmd reload
test "$(mainpid)" = "$pid"
wait "$client" || { tail -5 /tmp/client; exit 1; }
grep 'streams=8 delivered_each_way=2097152 ' /tmp/client
echo "service peak_bytes=$(head -1 "$group/memory.peak")"
grep -qx 'oom 0' "$group/memory.events"
grep -qx 'oom_kill 0' "$group/memory.events"
kill -KILL "$pid"
for i in $(seq 1 80); do
    if systemctl is-active --quiet V2bX.service && test "$(mainpid)" != "$pid"; then break; fi
    sleep 0.2
done
cmd is-active
next=$(mainpid)
test "$next" -gt 1 && test "$next" != "$pid" || exit 1
/loopcheck "$next" 8
cmd stop
tail -12 /run/service.log
test ! -d /run/V2bX
grep -Eq 'sessions=[0-9]+ streams=[0-9]+ rejected=[0-9]+' /run/service.log
echo "systemd lifecycle passed"
