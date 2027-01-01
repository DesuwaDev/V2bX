package desuwa

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/DesuwaDev/Desuwa-Core/service"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/protocol/socks"
	"github.com/sagernet/sing/protocol/socks/socks5"
)

// Observe the relay source address on the wire. A silent fallback to direct
// must fail this test even if the round trip otherwise succeeds.
func TestProxyUDPWire(t *testing.T) {
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := t.TempDir()
	echo, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	must(e)
	defer echo.Close()
	addr := freeAddress(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	start := func(p *Plan, ip string) *service.Host {
		h := new(service.Host)
		// Isolated fixtures only. Production keeps its private destination guard.
		p.File.Nodes[0].Allow = []string{"127.0.0.0/8"}
		p.File.Nodes[0].SendIP = ip
		must(h.Start(ctx, p.File, 0))
		t.Cleanup(h.Close)
		return h
	}
	relay, e := Load(fixture(t, dir, "relay.yaml", strings.Replace(gatewayFixture, "11807", fmt.Sprint(netip.MustParseAddrPort(addr).Port()), 1)))
	must(e)
	start(relay, "127.0.0.2")
	for _, name := range []string{"yaml", "json"} {
		target := freeAddress(t)
		port := netip.MustParseAddrPort(target).Port()
		upstream := netip.MustParseAddrPort(addr).Port()
		cfg := fmt.Sprintf(`mixed-port: %d
authentication: ["tester:long-fixture-password"]
external-controller: %s
secret: controlled-fixture-token
proxies:
  - {name: hop, type: socks5, server: 127.0.0.1, port: %d, username: tester, password: long-fixture-password, udp: true}
proxy-groups:
  - {name: pick, type: select, proxies: [hop, DIRECT]}
rules: ["NETWORK,UDP,pick","MATCH,DIRECT"]
`, port, freeAddress(t), upstream)
		if name == "json" {
			cfg = fmt.Sprintf(`{"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":%d,"users":[{"username":"tester","password":"long-fixture-password"}]}],
 "experimental":{"clash_api":{"external_controller":%q,"secret":"controlled-fixture-token"}},
 "outbounds":[{"tag":"hop","type":"socks","server":"127.0.0.1","server_port":%d,"username":"tester","password":"long-fixture-password","network":"udp"},{"type":"direct","tag":"out"},{"type":"selector","tag":"pick","outbounds":["hop","out"]}],
 "route":{"rules":[{"network":"udp","outbound":"pick"}],"final":"out"}}`, port, freeAddress(t), upstream)
		}
		p, e := Load(fixture(t, dir, "entry."+name, cfg))
		must(e)
		h := start(p, "127.0.0.1")
		for _, want := range []string{"127.0.0.2", "127.0.0.1"} {
			if want == "127.0.0.1" {
				next, e := p.selectMember("pick", "DIRECT")
				must(e)
				must(h.Replace(ctx, next.File))
			}
			until := time.Now().Add(3 * time.Second)
			control, e := net.DialTimeout("tcp", target, 2*time.Second)
			must(e)
			defer control.Close()
			must(control.SetDeadline(until))
			ack, e := socks.ClientHandshake5(control, socks5.CommandUDPAssociate, M.Socksaddr{Addr: netip.IPv4Unspecified()}, "tester", "long-fixture-password")
			must(e)
			bind := ack.Bind
			bind.Addr = netip.MustParseAddr("127.0.0.1")
			data, e := net.DialTimeout("udp", bind.String(), 2*time.Second)
			must(e)
			must(data.SetDeadline(until))
			link := socks.NewAssociatePacketConn(data, bind, control)
			defer link.Close()
			must(echo.SetDeadline(until))
			_, e = link.WriteTo([]byte("ping"), echo.LocalAddr())
			must(e)
			var b [64]byte
			n, from, e := echo.ReadFromUDPAddrPort(b[:])
			must(e)
			if from.Addr().String() != want || string(b[:n]) != "ping" {
				t.Fatal(name, from, want, n)
			}
			_, e = echo.WriteToUDPAddrPort([]byte("pong"), from)
			must(e)
			n, _, e = link.ReadFrom(b[:])
			must(e)
			if string(b[:n]) != "pong" {
				t.Fatal("reply")
			}
			link.Close()
			t.Log(name, "observed", want)
		}
	}
}
