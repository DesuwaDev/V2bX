#!/bin/sh
# Run only via Desuwa-Core/scripts/vm/run.sh.
set -eu
test -f /desuwa-vm-root && grep -qw 'desuwa_vm=1' /proc/cmdline || exit 2
test "$(ls /sys/class/net)" = lo || exit 2
echo 201326592 >/sys/fs/cgroup/lab/memory.max
/unit -test.v -test.count=2 -test.skip "^TestPanelPolling$" -test.timeout=100s
/unit -test.v -test.run "^TestPanelPolling$" -test.timeout=60s
/race -test.v -test.timeout=140s
/upgrade -test.v -test.timeout=60s
/panel -test.v -test.timeout=60s
export V2BX_TOKEN=fixture-panel-token
/v2bx version | grep 'Desuwa Core'
printf 'http://127.0.0.1\n127.0.0.1\n1\n7\n\n\n' | /v2bx configure -c /tmp/generated.json
test "$(stat -c %a /tmp/generated.json)" = 600
/v2bx check -c /tmp/generated.json
if /v2bx check --invalid; then exit 1; fi
before=$(sha256sum /tmp/generated.json)
if printf '0\n' | /v2bx configure -c /tmp/generated.json; then exit 1; fi
test "$before" = "$(sha256sum /tmp/generated.json)"
if printf 'http://127.0.0.1:1\n127.0.0.1\n1\n7\n\n\nyes\n' | /v2bx configure --check-panel -c /tmp/generated.json; then exit 1; fi
test "$before" = "$(sha256sum /tmp/generated.json)"
echo 'cancelled and invalid edits kept existing configuration'
if test -x /arm64; then
    /qemu /arm64 version | grep 'Desuwa Core'
    /qemu /arm64 check -c /tmp/generated.json
fi
