package desuwa

import (
	"context"
	"crypto/sha256"
	"fmt"
	"golang.org/x/net/proxy"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DesuwaDev/Desuwa-Core/service"
)

const sourceConfig = `mixed-port: 18888
authentication: ["demo:long-fixture-password"]
proxy-providers:
  feed:
    type: inline
    payload:
      - {name: a, type: socks5, server: 127.0.0.1, port: 1080}
      - {name: b, type: http, server: 127.0.0.1, port: 1081}
proxy-groups:
  - {name: a, type: select, use: [feed], filter: "^a"}
  - {name: both, type: fallback, use: [feed], exclude-filter: "^a"}
rules:
  - DOMAIN,one.test,a
  - MATCH,both
`

func TestProxySources(t *testing.T) {
	dir := t.TempDir()
	check := func(body string) (*Plan, error) {
		plan, e := Load(fixture(t, dir, "profiles.yaml", body))
		if e != nil {
			return nil, e
		}
		return plan, service.Check(context.Background(), plan.File, false)
	}
	for _, cfg := range []string{sourceConfig, strings.ReplaceAll(sourceConfig, "use: [feed]", "include-all-providers: true")} {
		p, e := check(cfg)
		if e != nil {
			t.Fatal(e)
		}
		raw := string(p.File.Nodes[0].LocalPolicy)
		for _, marker := range []string{"_desuwa_source_0", "_desuwa_source_1", "1080", "1081"} {
			if !strings.Contains(raw, marker) {
				t.Fatal("missing imported member", marker)
			}
		}
	}
	for _, change := range [][2]string{
		{"^a", "^nothing"}, {"^a", "["}, {"name: b", "name: a"}, {"type: socks5", "type: direct"},
		{"use: [feed]", "use: [bad]"}, {"use: [feed]", "use: [feed,feed]"},
		{"MATCH,both", "MATCH,_desuwa_source_0"}, {"type: inline", "type: http"},
		{"name: b", "name: DIRECT"}, {"name: b", "name: _desuwa_source_0"},
	} {
		if _, e := check(strings.Replace(sourceConfig, change[0], change[1], 1)); e == nil {
			t.Fatal("accepted invalid source", change)
		}
	}
	file := fixture(t, dir, "members.yaml", "proxies:\n  - {name: a, type: http, server: 127.0.0.1, port: 1080}\n  - {name: b, type: http, server: 127.0.0.1, port: 1081}\n")
	cfg := sourceConfig[:strings.Index(sourceConfig, "    type: inline")] + "    type: file\n    path: members.yaml\n" + sourceConfig[strings.Index(sourceConfig, "proxy-groups:"):]
	p, e := check(cfg)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, name := range p.Paths {
		if filepath.Clean(name) == file {
			found = true
		}
	}
	if !found {
		t.Fatal("no provider watcher")
	}
	if os.WriteFile(file, []byte("proxies: []\nrules: [MATCH,DIRECT]\n"), 0600) != nil {
		t.Fatal("write fixture")
	}
	if _, e := check(cfg); e == nil {
		t.Fatal("provider injected rules")
	}
}

func TestProviderIntegrity(t *testing.T) {
	raw := "proxies: [{name: a, type: http, server: 127.0.0.1, port: 8080}]"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, raw) }))
	defer srv.Close()
	p := &Plan{remoteClient: srv.Client()}
	s := metaSource{Type: "http", URL: srv.URL + "/private?token=fixture", Interval: 300, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))}
	list, e := s.read(p, "")
	if e != nil || len(list) != 1 || list[0].Port != 8080 || p.Refresh != 5*time.Minute {
		t.Fatal("provider response or refresh", e)
	}
	s.SHA256 = "invalid"
	if _, e := s.read(p, ""); e == nil || strings.Contains(e.Error(), "token") {
		t.Fatal("digest or redaction")
	}
}

func TestProviderTransfer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dir := t.TempDir()
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != "CONNECT" || req.Host != "127.0.0.1:12345" {
			http.Error(w, "unexpected target", 403)
			return
		}
		c, b, e := w.(http.Hijacker).Hijack()
		if e != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(3 * time.Second))
		fmt.Fprint(b, "HTTP/1.1 200 OK\r\n\r\n")
		b.Flush()
		var buf [4]byte
		if _, e := io.ReadFull(b, buf[:]); e == nil && string(buf[:]) == "ping" {
			fmt.Fprint(c, "pong")
		}
	}))
	defer gate.Close()
	port := gate.Listener.Addr().(*net.TCPAddr).Port
	cfg := strings.Replace(sourceConfig, "port: 1081", fmt.Sprintf("port: %d", port), 1)
	plan, e := Load(fixture(t, dir, "gateway.yaml", cfg))
	if e != nil {
		t.Fatal(e)
	}
	n := &plan.File.Nodes[0]
	n.Allow = []string{"127.0.0.1/32"}
	var h service.Host
	defer h.Close()
	if e := h.Start(ctx, plan.File, 0); e != nil {
		t.Fatal(e)
	}
	d, e := proxy.SOCKS5("tcp", n.Listen, &proxy.Auth{User: "demo", Password: "long-fixture-password"}, proxy.Direct)
	if e != nil {
		t.Fatal(e)
	}
	c, e := d.(proxy.ContextDialer).DialContext(ctx, "tcp", "127.0.0.1:12345")
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, e = c.Write([]byte("ping")); e != nil {
		t.Fatal(e)
	}
	var b [4]byte
	if _, e = io.ReadFull(c, b[:]); e != nil || string(b[:]) != "pong" {
		t.Fatal("provider did not carry payload", e)
	}
}
