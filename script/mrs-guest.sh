#!/bin/sh
set -eu
test -f /desuwa-vm-root && grep -qw 'desuwa_vm=1' /proc/cmdline || exit 2
test "$(ls /sys/class/net)" = lo || exit 2
cd /tmp
mkdir -m700 /tmp/meta
printf '%s\n' '+.example.org' 'exact.test' '.only.test' '*.single.test' 'a.*.b.test' > domains.txt
printf '%s\n' '1.1.1.0/24' '10.5.0.0/16' '2606:4700::/32' > ranges.txt
/mh convert-ruleset domain text domains.txt domains.mrs
/mh convert-ruleset ipcidr text ranges.txt ranges.mrs
cat > /tmp/meta/config.yaml <<'EOF'
mixed-port: 11808
authentication: ["demo:long-fixture-password"]
rule-providers:
  sites: {type: file, format: mrs, behavior: domain, path: domains.mrs}
  ips: {type: file, format: mrs, behavior: ipcidr, path: ranges.mrs}
rules:
  - RULE-SET,sites,REJECT
  - RULE-SET,ips,REJECT
  - MATCH,DIRECT
EOF
cp domains.mrs ranges.mrs /tmp/meta/
/mh -d /tmp/meta -t -f /tmp/meta/config.yaml
/node check -c /tmp/meta/config.yaml
for pair in "deep.example.org reject" "example.org reject" "nonexample.org direct" "sub.only.test reject" "only.test direct" "test.single.test reject" "sub.test.single.test direct" "exact.test reject" "a.label.b.test reject" "other.label.b.test direct";do
 set -- $pair;echo "$1 $2";/node trace -c /tmp/meta/config.yaml --target 8.8.4.4:80 --domain "$1"|grep "tcp  $2"
done
/node trace -c /tmp/meta/config.yaml --target 1.1.1.1:53|grep 'tcp  reject'
/node trace -c /tmp/meta/config.yaml --target '[2606:4700::1111]:53'|grep 'tcp  reject'
cat > /tmp/meta/udp.yaml <<'EOF'
mixed-port: 11809
authentication: ["demo:long-fixture-password"]
proxies:
  - {name: edge, type: socks5, server: 127.0.0.1, port: 19801, udp: true}
proxy-groups:
  - {name: proxy, type: select, proxies: [edge, DIRECT]}
rules:
  - NETWORK,UDP,proxy
  - MATCH,DIRECT
EOF
/mh -d /tmp/meta -t -f /tmp/meta/udp.yaml
/node trace -c /tmp/meta/udp.yaml --target 8.8.8.8:443 --network udp | grep 'udp  proxy'
/node trace -c /tmp/meta/udp.yaml --target 8.8.8.8:443 | grep 'tcp  direct'
sed 's/type: select,/type: select, disable-udp: true,/' /tmp/meta/udp.yaml >/tmp/off.yaml
/node trace -c /tmp/off.yaml --target 8.8.8.8:443 --network udp | grep 'udp  reject'
cat >/tmp/gateway.json <<'EOF'
{"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":11810,"users":[{"username":"tester","password":"long-fixture-password"}]}],
 "experimental":{"clash_api":{"external_controller":"127.0.0.1:19870","secret":"controlled-fixture-token"}},
 "outbounds":[{"type":"socks","tag":"hop","server":"127.0.0.1","server_port":19801,"network":"udp"},{"type":"direct","tag":"out"},{"type":"selector","tag":"pick","outbounds":["hop","out"]}],
 "route":{"rules":[{"network":"udp","outbound":"pick"}],"final":"out"}}
EOF
/sb check -c /tmp/gateway.json
/node check -c /tmp/gateway.json
/node trace -c /tmp/gateway.json --target 1.1.1.1:443 --network udp | grep 'udp  proxy'
/node trace -c /tmp/gateway.json --target 1.1.1.1:443 | grep 'tcp  direct'
/unit -test.v -test.run '^Test(MRS|ProxyUDP|LocalAPI)' -test.timeout=45s
echo 'Mihomo binary rule cross-check passed'
