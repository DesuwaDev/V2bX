package desuwa

import (
	"context"
	"fmt"
	"github.com/DesuwaDev/Desuwa-Core/service"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

const gatewayFixture = "mixed-port: 11807\nauthentication: ['tester:long-fixture-password']\n"

func TestProxyUDP(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		options string
		bad     bool
	}{
		{"type: vless, uuid: ccd265ba-e686-4b7f-bd57-41ae648421b2, udp: true, packet-encoding: packetaddr", false},
		{"type: vmess, uuid: ccd265ba-e686-4b7f-bd57-41ae648421b2, xudp: true", false},
		{"type: tuic, uuid: ccd265ba-e686-4b7f-bd57-41ae648421b2, password: long-passphrase, congestion-controller: bbr, udp: true", false},
		{"type: hysteria, auth-str: long-passphrase, up: 20 Mbps, down: 100, udp: true", false},
		{"type: hysteria2, password: long-passphrase, obfs: salamander, obfs-password: long-obfs-password, udp: true", false},
		{"type: http, udp: true", true}, {"type: socks5, packet-encoding: xudp", true},
		{"type: socks5, udp: false, xudp: true", true}, {"type: socks5, tls: true, udp: true", true},
		{"type: vless, uuid: ccd265ba-e686-4b7f-bd57-41ae648421b2, packet-addr: true, xudp: true", true},
	} {
		s := gatewayFixture + "proxies:\n  - {name: edge, server: 127.0.0.1, port: 1080, " + tc.options + "}\nrules: ['NETWORK,UDP,edge','MATCH,DIRECT']\n"
		p, e := Load(fixture(t, dir, "udp.yaml", s))
		if e == nil {
			p.File.Nodes[0].Trace = &service.Trace{Network: "udp", Target: "8.8.8.8:443"}
			e = service.Check(t.Context(), p.File, false)
			if e == nil && !tc.bad && p.File.Nodes[0].Trace.Action != "proxy" {
				t.Fatal(tc, p.File.Nodes[0].Trace)
			}
		}
		if (e != nil) != tc.bad {
			t.Fatal(tc, e)
		}
	}
}

func freeAddress(t *testing.T) string {
	t.Helper()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	return l.Addr().String()
}

func TestLocalAPI(t *testing.T) {
	dir := t.TempDir()
	addr := freeAddress(t)
	const key = "controller-unit-secret"
	cfg := "external-controller: " + addr + "\nsecret: " + key + "\n" + gatewayFixture + `proxies:
  - {name: edge, type: socks5, server: 127.0.0.1, port: 19870, username: tester, password: upstream-password, udp: true}
proxy-groups:
  - {name: pick, type: select, proxies: [edge, DIRECT, REJECT]}
rules:
  - MATCH,pick
`
	file := fixture(t, dir, "ctrl.yaml", cfg)
	p, e := Load(file)
	if e != nil {
		t.Fatal(e)
	}
	var h service.Host
	ctx, stop := context.WithCancel(t.Context())
	defer h.Close()
	defer stop()
	if e = h.Start(ctx, p.File, 0); e != nil {
		t.Fatal(e)
	}
	api, e := OpenController(p, "test")
	if e != nil {
		t.Fatal(e)
	}
	defer api.Close()
	done := make(chan struct{})
	go func(p *Plan) {
		defer close(done)
		for {
			select {
			case req := <-api.Changes():
				p = req.Apply(ctx, api, p, &h)
			case <-ctx.Done():
				return
			}
		}
	}(p)
	defer func() { stop(); <-done }()
	client := &http.Client{Timeout: 5 * time.Second}
	do := func(method, path, token, body string, status int, marker string) {
		t.Helper()
		r, e := http.NewRequest(method, "http://"+addr+path, strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("Authorization", "Bearer "+token)
		resp, e := client.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		b, e := io.ReadAll(resp.Body)
		if e != nil || resp.StatusCode != status || !strings.Contains(string(b), marker) {
			t.Fatal(resp.StatusCode, status, e)
		}
		for _, secret := range []string{key, "tester", "upstream-password", "long-fixture-password", "19870"} {
			if strings.Contains(string(b), secret) {
				t.Fatal("secret in API response")
			}
		}
	}
	do("GET", "/version", "wrong", "", 401, "")
	do("GET", "/version", key, "", 200, "test")
	do("GET", "/proxies", key, "", 200, `"now":"edge"`)
	do("PUT", "/proxies/pick", key, `{"name":"missing"}`, 400, "")
	do("PUT", "/proxies/pick", key, strings.Repeat(" ", 4100), 400, "")
	do("PUT", "/proxies/pick", "wrong", `{"name":"REJECT"}`, 401, "")
	do("GET", "/proxies/pick", key, "", 200, `"now":"edge"`)
	for _, name := range []string{"REJECT", "DIRECT", "edge"} {
		do("PUT", "/proxies/pick", key, fmt.Sprintf(`{"name":%q}`, name), 204, "")
		do("GET", "/proxies/pick", key, "", 200, `"now":"`+name+`"`)
	}
	if b, e := os.ReadFile(file); e != nil || string(b) != cfg {
		t.Fatal("selection wrote configuration")
	}
	for _, bad := range []string{strings.Replace(cfg, addr, "0.0.0.0:9090", 1), strings.Replace(cfg, key, "weak", 1), strings.Replace(cfg, addr, "localhost:9090", 1)} {
		if _, e = Load(fixture(t, dir, "bad.yaml", bad)); e == nil {
			t.Fatal("invalid controller accepted")
		}
	}
}
