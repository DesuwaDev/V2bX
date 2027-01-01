#!/bin/sh
# Isolated guest, no host IO or live credentials.
set -eu
test -f /desuwa-vm-root && grep -qw 'desuwa_vm=1' /proc/cmdline
test "$(ls /sys/class/net)" = lo
export V2BX_TOKEN=wizard-local-test-only
dir=/etc/V2bX
cfg=$dir/config.json
bin=/usr/local/V2bX/V2bX
menu=/usr/bin/V2bX
sh /pkg/deploy.sh
"$bin" is-example -c "$cfg"
sh /pkg/deploy.sh
"$bin" is-example -c "$cfg"
printf 'http://127.0.0.1\n::\n8\n4\n\n4\nnode.wizard.test\n\n\n' | "$bin" configure -c "$cfg" 2>/tmp/prompts
if grep -q '已有配置' /tmp/prompts;then exit 1;fi
test -z "$(find /etc/V2bX -name 'config.json.bak.*')"
test "$(stat -c %a "$cfg")" = 600
"$bin" check -c "$cfg"
echo 'wizard pristine and repeat install OK'
before=$(sha256sum "$cfg")
if printf 'http://127.0.0.1\n::\n1\n1\n\n\nn\n'|"$bin" configure -c "$cfg" 2>/tmp/cancel;then exit 1;fi
grep -q '已有配置' /tmp/cancel
test "$before" = "$(sha256sum "$cfg")"
if printf 'http://127.0.0.1:1\n::\n8\n7\n\n4\nskip.wizard.test\n\n\nyes\n'|"$bin" configure --check-panel -c "$cfg" 2>/tmp/failed;then exit 1;fi
test "$before" = "$(sha256sum "$cfg")"
test ! -f "$dir/self-skip.wizard.test.cer"
test -z "$(find /etc/V2bX -name 'config.json.bak.*')"
echo 'rejected panel and cancellation kept original OK'
cp "$dir/self-node.wizard.test.cer" /tmp/tls.crt
cp "$dir/self-node.wizard.test.key" /tmp/tls.key
if printf '1\n3\nwrong.test\ny\n/tmp/tls.crt\n/tmp/tls.key\nyes\n' | "$bin" configure --mode cert 2>/tmp/failed;then exit 1;fi
test "$before" = "$(sha256sum "$cfg")"
printf '1\n3\nnode.wizard.test\ny\nrelative/path\n/tmp/tls.crt\n/tmp/tls.key\nyes\n' | "$bin" configure --mode cert 2>/tmp/prompts
grep -q 'CertMode.*file' "$cfg"
grep -q '/tmp/tls.crt' "$cfg"
test "$(stat -c %a "$cfg".bak.*)" = 600
grep -q 'CertMode.*self' "$cfg".bak.*
echo 'custom paths, SAN validation and protected backup OK'
printf 'http://127.0.0.1\n127.0.0.1\n1\n7\n\n\nyes\n'| "$bin" configure --mode add 2>/tmp/prompts
"$bin" check |grep 'nodes=2'
printf '1\n6\n\n\n\n\n\nyes\n' | "$bin" configure --mode network 2>/tmp/prompts
"$bin" inspect |grep 'ipv4_only.*IPv6'
printf '2\nyes\n' | "$bin" configure --mode remove 2>/tmp/prompts
"$bin" check|grep 'nodes=1'
if "$bin" inspect|grep -q "$V2BX_TOKEN";then exit 1;fi
printf '3\n\n15\n\n0\n'|/bin/bash "$menu" >/tmp/menu
grep -q 'ipv4_only' /tmp/menu
grep -q 'configuration OK' /tmp/menu
"$bin" trace --target '[2606:4700:4700::1111]:443' | grep -q 'tcp  reject'
"$bin" trace --target 1.1.1.1:443 --domain fixture.test | grep -q 'tcp  direct'
printf '33\n1.1.1.1:443\nfixture.test\n\n\nn\n\n0\n' | /bin/bash "$menu" >/tmp/trace
grep -q 'tcp  direct' /tmp/trace
echo 'policy trace CLI and menu without a live destination OK'
echo 'menu, node add/remove, address policy and redaction OK'

for width in 20 25 32 38 39 56 57 80 88 89 120; do
    printf '0\n' | COLUMNS=$width TERM=xterm /bin/bash "$menu" menu >/tmp/grid
    if grep -q "$(printf '\033')" /tmp/grid;then exit 1;fi
    printf 'VIEW %s\n' "$width"
    cat /tmp/grid
    printf '\nENDVIEW\n'
    for id in $(seq 1 33); do
        grep -Eq "(^|[[:space:]])$id " /tmp/grid || exit 1
    done
done
printf '0\n' | COLUMNS=80 /bin/bash "$menu" menu --color=always >/tmp/color
grep -q "$(printf '\033')\[1;36m" /tmp/color
grep -q "$(printf '\033')\[1;31m32" /tmp/color
printf '0\n'| COLUMNS=80 NO_COLOR=1 /bin/bash "$menu" menu --color >/tmp/plain
if grep -q "$(printf '\033')" /tmp/plain;then exit 1;fi
printf 'c\n\nq\n'|/bin/bash "$menu" >/tmp/key
grep -q 'configuration OK' /tmp/key
if grep -q "$V2BX_TOKEN" /tmp/color;then exit 1;fi
# A real pseudo terminal exercises automatic color and actual stty width.
printf '0\n' | TERM=xterm-256color /pty-script -q -e -c 'stty rows 24 cols 80; /bin/bash /usr/bin/V2bX menu' /dev/null >/tmp/tty
grep -q "$(printf '\033')\[1;36m" /tmp/tty
grep -q "$(printf '\033')\[1;31m32" /tmp/tty
grep -q '节点配置.*服务管理.*状态诊断' /tmp/tty
printf '0\n' | TERM=xterm-256color /pty-script -q -e -c 'stty rows 40 cols 32; /bin/bash /usr/bin/V2bX menu --no-color' /dev/null >/tmp/ttyplain
if grep -q "$(printf '\033')\|节点配置.*服务管理" /tmp/ttyplain;then exit 1;fi
echo 'compact menu, PTY sizing, shortcuts, color and plain output OK'
