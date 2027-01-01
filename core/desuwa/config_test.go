package desuwa

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DesuwaDev/Desuwa-Core/service"
	"golang.org/x/net/proxy"
)

func fixture(t *testing.T, dir, name, body string) string {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestProfiles(t *testing.T) {
	dir := t.TempDir()
	node := fixture(t, dir, "node.json", `{
  // legacy nested configuration
  "ApiConfig":{"ApiHost":"https://example.invalid","NodeID":42,"ApiKey":"never-serialize-credential","NodeType":"ss"},
  "Options":{"CoreName":"old","ListenIP":"127.0.0.1","Port":2443,"LimitConfig":{"DeviceLimit":2,"ConnLimit":5,"SpeedLimit":16},"SingOptions":{"EnableTFO":true}}
 }`)
	p, e := Load(fixture(t, dir, "config", fmt.Sprintf(`{"Cores":[{"Type":"sing","Name":"old","NTP":{"Enable":false,"Server":"time.apple.com","ServerPort":0}}],"Nodes":[{"Include":%q}]}`, node)))
	if e != nil {
		t.Fatal(e)
	}
	n := p.File.Nodes[0]
	l := n.Panel.Link
	if n.Protocol != "shadowsocks" || !n.FastOpen || l.Port != 2443 || l.Speed != 16 || l.Devices != 2 || l.Streams != 5 || !n.Panel.Audit || !n.Panel.Chains || !n.Panel.Routing {
		t.Fatal("profile data lost")
	}
	wire, e := json.Marshal(p.File)
	if e != nil || bytes.Contains(wire, []byte("never-serialize-credential")) {
		t.Fatal("credential leaked")
	}
	if e = service.Check(t.Context(), p.File, false); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{`"Port":-1`, `"ListenPort":65536`, `"ListenPort":443,"Port":444`, `"Typo":true`, `"CoreName":"unknown"`, `"EnableFallback":true`, `"ApiKeyEnv":"TOKEN"`, `"RequireReality":true`} {
		if _, err := Load(fixture(t, dir, "bad", `{"Nodes":[{"NodeType":"ss","ApiKey":"secret-test","NodeID":7,`+bad+`}]}`)); err == nil || strings.Contains(err.Error(), "secret-test") {
			t.Fatalf("invalid input accepted or disclosed: %s", bad)
		}
	}
}

func TestConcurrencyInheritAndReset(t *testing.T) {
	p, err := Load(fixture(t, t.TempDir(), "config", `{
	  "max_total_sessions":12800, "max_total_streams":19200, "max_total_udp_streams":3200,
	  "Cores":[{"Type":"desuwa","DesuwaOptions":{"max_sessions":750,"max_streams":900,"max_udp_streams":128}}],
	  "Nodes":[
	    {"NodeID":1,"NodeType":"vless","ApiKey":"local"},
	    {"NodeID":2,"NodeType":"vless","ApiKey":"local","DesuwaOptions":{"max_sessions":0,"max_streams":0,"max_udp_streams":0},"LimitConfig":{"ConnLimit":7}}
	  ]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	f := p.File
	if len(f.Nodes) != 2 || f.MaxTotalSessions != 12800 || f.MaxTotalStreams != 19200 || f.MaxTotalUDP != 3200 {
		t.Fatal("lost global limits")
	}
	a, b := f.Nodes[0], f.Nodes[1]
	if a.MaxSessions != 750 || a.MaxStreams != 900 || a.MaxUDP != 128 {
		t.Fatal("profile caps lost")
	}
	if b.MaxSessions != 0 || b.MaxStreams != 0 || b.MaxUDP != 0 || b.Panel.Link.Streams != 7 {
		t.Fatal("automatic mode must preserve the user cap")
	}
}

func TestImplicitProfile(t *testing.T) {
	p, e := Load(fixture(t, t.TempDir(), "config", `{"Cores":[{"Type":"sing","DesuwaOptions":{"idle_seconds":83}},{"Type":"xray","DesuwaOptions":{"idle_seconds":74}}],"Nodes":[{"ApiKey":"local","NodeID":1,"NodeType":"anytls"},{"ApiKey":"local","NodeID":2,"NodeType":"vmess"}]}`))
	if e != nil {
		t.Fatal(e)
	}
	if p.File.Nodes[0].Idle != 83 || p.File.Nodes[1].Idle != 74 {
		t.Fatal("wrong legacy profile")
	}
}

func TestInstallerProfiles(t *testing.T) {
	body, e := os.ReadFile("/initconfig.sh")
	if os.IsNotExist(e) {
		t.Skip("requires installer VM fixtures")
	}
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	for _, f := range []string{"route.json", "custom_outbound.json", "sing_origin.json", "hy2config.yaml"} {
		_, tail, found := strings.Cut(string(body), "cat <<EOF > /etc/V2bX/"+f+"\n")
		data, _, end := strings.Cut(tail, "\nEOF")
		if !found || !end {
			t.Fatalf("missing %s", f)
		}
		fixture(t, dir, f, strings.ReplaceAll(data, "$dnsstrategy", "ipv4_only"))
	}
	for _, file := range []string{"geoip.dat", "geosite.dat"} {
		if e = os.Symlink("/"+file, filepath.Join(dir, file)); e != nil {
			t.Fatal(e)
		}
	}
	p, e := Load(fixture(t, dir, "config", strings.ReplaceAll(`{
 "Cores":[
 {"Type":"xray","RouteConfigPath":"@/route.json","OutboundConfigPath":"@/custom_outbound.json"},
 {"Type":"sing","OriginalPath":"@/sing_origin.json","NTP":{"Enable":false,"Server":"time.apple.com","ServerPort":0}},
 {"Type":"hysteria2"}],
 "Nodes":[
 {"Core":"xray","ApiKey":"test","NodeID":1,"NodeType":"vmess","SendIP":"0.0.0.0","EnableUot":true,"EnableTFO":true,"DNSType":"UseIPv4"},
 {"Core":"sing","ApiKey":"test","NodeID":2,"NodeType":"shadowsocks","TCPFastOpen":true,"SniffEnabled":true},
 {"Core":"hysteria2","ApiKey":"test","NodeID":3,"NodeType":"hysteria2","ListenIP":"","Hysteria2ConfigPath":"@/hy2config.yaml","CertConfig":{"CertMode":"self","CertDomain":"localhost","CertFile":"@/cert","KeyFile":"@/key"}}]}`, "@", dir)))
	if e != nil {
		t.Fatal(e)
	}
	if e = p.Certificates(t.Context()); e != nil {
		t.Fatal(e)
	}
	if _, e = tls.LoadX509KeyPair(dir+"/cert", dir+"/key"); e != nil {
		t.Fatal(e)
	}
	if st, e := os.Stat(dir + "/key"); e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("key mode")
	}
	if len(p.File.Nodes) != 3 || p.File.Nodes[2].LocalDeny == nil || p.File.Nodes[2].QUICWindow.Stream != 8388608 {
		t.Fatal("missing HY2 limits or ACL")
	}
	for _, n := range p.File.Nodes[:2] {
		if len(n.Panel.Link.Rules) == 0 || n.DomainStrategy != "ipv4_only" {
			t.Fatal("missing route policy")
		}
	}
	if e = service.Check(t.Context(), p.File, false); e != nil {
		t.Fatal(e)
	}
}

func TestOverrideAndReload(t *testing.T) {
	const secret = "fixture-user-012345"
	var bad atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.RemoteAddr, "127.0.0.2:") || r.URL.Query().Get("token") != "local-key" || r.Header.Get("X-V2bX-Core") != "desuwa" || r.Header.Get("X-V2bX-Features") != "audit,chains,upgrade" {
			t.Error("wrong panel source, identity or capabilities")
		}
		switch filepath.Base(r.URL.Path) {
		case "config":
			if bad.Load() {
				io.WriteString(w, `{"protocol":"http","server_port":19101}`)
				return
			}
			io.WriteString(w, `{"protocol":"socks","server_port":19101}`)
		case "user":
			io.WriteString(w, `{"users":[{"id":7,"uuid":"fixture-user-012345"}]}`)
		case "alivelist":
			io.WriteString(w, `{}`)
		default:
			io.WriteString(w, `{"data":true}`)
		}
	}))
	defer api.Close()
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.RemoteAddr, "127.0.0.2:") {
			t.Error("SendIP not applied")
		}
		io.WriteString(w, "hello")
	}))
	defer dest.Close()
	dir := t.TempDir()
	plan := func(port int) service.File {
		t.Helper()
		p, e := Load(fixture(t, dir, "config", fmt.Sprintf(`{"drain_seconds":1,"Nodes":[{"NodeID":7,"NodeType":"socks","ListenIP":"127.0.0.1","SendIP":"127.0.0.2","ApiSendIP":"127.0.0.2","ListenPort":%d,"ApiHost":%q,"ApiKey":"local-key","DesuwaOptions":{"allow_private":["127.0.0.1/32"]}}]}`, port, api.URL)))
		if e != nil {
			t.Fatal(e)
		}
		return p.File
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var h service.Host
	defer h.Close()
	if e := h.Start(ctx, plan(19091), 0); e != nil {
		t.Fatal(e)
	}
	exchange := func(port int) {
		t.Helper()
		d, e := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", port), &proxy.Auth{User: secret, Password: secret}, proxy.Direct)
		if e != nil {
			t.Fatal(e)
		}
		client := &http.Client{Transport: &http.Transport{DialContext: d.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}, Timeout: 3 * time.Second}
		resp, e := client.Get(dest.URL)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		data, e := io.ReadAll(resp.Body)
		if e != nil || string(data) != "hello" {
			t.Fatal("broken data path")
		}
	}
	exchange(19091)
	bad.Store(true)
	if e := h.Replace(ctx, plan(19092)); e == nil {
		t.Fatal("accepted wrong protocol")
	}
	exchange(19091)
	bad.Store(false)
	if e := h.Replace(ctx, plan(19092)); e != nil {
		t.Fatal(e)
	}
	exchange(19092)
	if e := h.Replace(ctx, plan(0)); e != nil {
		t.Fatal(e)
	}
	exchange(19101)
}
