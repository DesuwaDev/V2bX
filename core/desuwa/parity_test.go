package desuwa

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compress/zlib"
	"github.com/DesuwaDev/Desuwa-Core/service"
	"github.com/sagernet/sing/common/domain"
)

const exampleMeta = `mode: rule
ipv6: false
proxies:
  - {name: tunnel, type: socks5, server: 127.0.0.1, port: 1080, username: unit, password: fixture}
proxy-groups:
  - {name: fastest, type: url-test, proxies: [tunnel, DIRECT], url: "https://example.org/", interval: 300, tolerance: 50}
  - {name: pick, type: select, proxies: [fastest, DIRECT]}
rules:
  - DOMAIN,local.test,DIRECT
  - AND,((DOMAIN-SUFFIX,example.org),(NETWORK,TCP)),pick
  - NOT,((DST-PORT,443)),REJECT
  - MATCH,DIRECT
`

func TestMetaProfile(t *testing.T) {
	path := t.TempDir()
	load := func(body string) (*Plan, error) {
		cfg := fixture(t, path, "meta.yaml", body)
		config := fixture(t, path, "config.json", fmt.Sprintf(`{"Cores":[{"Type":"mihomo","OriginalPath":%q}],"Nodes":[{"Core":"clash.meta","ApiKey":"test","NodeID":1,"NodeType":"shadowsocks"}]}`, cfg))
		p, e := Load(config)
		if e != nil {
			return nil, e
		}
		return p, service.Check(context.Background(), p.File, false)
	}
	prof, e := load(exampleMeta)
	if e != nil {
		t.Fatal(e)
	}
	node := prof.File.Nodes[0]
	if node.DomainStrategy != "ipv4_only" || !bytes.Contains(node.Panel.Link.Rules, []byte("urltest")) || !bytes.Contains(node.Panel.Link.Rules, []byte("logical")) {
		t.Fatal("incomplete translation")
	}
	fixture(t, path, "domains.yaml", "payload:\n  - +.example.net\n")
	prof, e = load(`rule-providers:
  domains: {type: file, behavior: domain, path: domains.yaml}
dns:
  enable: true
  enhanced-mode: fake-ip
  nameserver: [1.1.1.1, 8.8.8.8]
  nameserver-policy:
    '+.example.org': 9.9.9.9
  fake-ip-filter: ['+.real.test']
hosts:
  fixed.test: 8.8.4.4
rules:
  - RULE-SET,domains,REJECT
  - MATCH,DIRECT
`)
	if e != nil {
		t.Fatal(e)
	}
	if len(prof.Paths) != 3 || prof.File.Nodes[0].DNSCapture == nil {
		t.Fatal("provider not watched or missing DNS capture")
	}
	for _, bad := range []string{"rules: [BROKEN]", "rules: ['DOMAIN,a.test,missing']", "external-controller: 0.0.0.0:9090", "rules: ['UNKNOWN,x,REJECT']", "rules: ['IP-CIDR,0.0.0.0/0,DIRECT,no-resolve']", "dns: {enable: true, enhanced-mode: broken}", "mode: rule\n---\nmode: global", strings.Replace(exampleMeta, "type: socks5", "type: socks5, skip-cert-verify: true", 1)} {
		if _, err := load(bad); err == nil {
			t.Fatal("accepted invalid YAML")
		}
	}
}
func TestSingBranchesGroupsAndFake(t *testing.T) {
	for _, profile := range []string{
		`{"outbounds":[{"type":"dns","tag":"resolver"},{"type":"direct","tag":"wan"}],"dns":{"fakeip":{"enabled":true,"inet4_range":"198.18.0.0/15"},"servers":[{"address":"local","tag":"real"},{"address":"fakeip","tag":"fake"}],"rules":[{"query_type":["A"],"server":"fake"}]},"route":{"rules":[{"port":53,"outbound":"resolver"}],"final":"wan"}}`,
		`{"dns":{"servers":[{"type":"fakeip","tag":"fake","inet4_range":"198.18.0.0/15"},{"type":"local","tag":"real"}],"final":"fake"},"route":{"rules":[{"action":"sniff"},{"protocol":"dns","action":"hijack-dns"}]}}`,
	} {
		p, e := loadSing(t, t.TempDir(), profile)
		if e != nil {
			t.Fatal(e)
		}
		c := p.File.Nodes[0].DNSCapture
		if c == nil || !c.UDP || !c.TCP || c.IPv4 != "198.18.0.0/15" {
			t.Fatal("missing capture")
		}
	}
	p, e := loadSing(t, t.TempDir(), `{"dns":{"servers":[{"tag":"a","address":"1.1.1.1"},{"tag":"b","address":"8.8.8.8"}]},"outbounds":[{"tag":"wan1","type":"direct","domain_resolver":"a"},{"tag":"wan2","type":"direct","domain_resolver":"b"}],"route":{"rules":[{"domain_suffix":"example.com","outbound":"wan1"}],"final":"wan2"}}`)
	if e != nil {
		t.Fatal(e)
	}
	if len(p.File.Nodes[0].ResolverPlans) != 2 {
		t.Fatal("missing resolver choices")
	}
	for _, bad := range []string{
		`{"route":{"rules":[{"action":"hijack-dns","port":80}]}}`,
		`{"dns":{"servers":[{"type":"fakeip","tag":"f","inet4_range":"0.0.0.0/0"}],"final":"f"},"route":{"rules":[{"port":53,"action":"hijack-dns"}]}}`,
		`{"route":{"rule_set":[{"type":"remote","tag":"foo","url":"http://127.0.0.1/list.json"}]}}`,
		`{"outbounds":[{"type":"selector","tag":"s","outbounds":["x"]}]}`,
		`{"outbounds":[{"type":"selector","tag":"s","outbounds":["a"]},{"type":"selector","tag":"a","outbounds":["s"]}]}`,
	} {
		if _, e := loadSing(t, t.TempDir(), bad); e == nil {
			t.Fatal("unsafe or ambiguous profile accepted")
		}
	}
}
func TestBoundedSRS(t *testing.T) {
	b := bytes.NewBufferString("SRS\x03")
	z := zlib.NewWriter(b)
	z.Write([]byte{1, 0, 2})
	var trie bytes.Buffer
	if e := domain.NewMatcher([]string{"exact.test"}, []string{"example.org"}, false).Write(&trie); e != nil {
		t.Fatal(e)
	}
	z.Write(trie.Bytes())
	z.Write([]byte{255, 0})
	z.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "deny.srs")
	const cfg = `{"route":{"rule_set":[{"type":"local","path":"deny.srs","tag":"set"}],"rules":[{"rule_set":"set","action":"reject"}]}}`
	if e := os.WriteFile(path, b.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	p, e := loadSing(t, dir, cfg)
	if e != nil {
		t.Fatal(e)
	}
	ok := false
	for _, set := range p.File.Nodes[0].Sets {
		if set.Site != nil {
			ok = set.Site("a.example.org") && set.Site("exact.test") && !set.Site("notexample.org")
		}
	}
	if !ok {
		t.Fatal("SRS match")
	}
	for i := 0; i < b.Len(); i++ {
		budget := 4096
		if _, err := new(localPolicy).binaryRules(b.Bytes()[:i], &budget); err == nil {
			t.Fatalf("truncation accepted at %d", i)
		}
	}
	if external := os.Getenv("SRS_REFERENCE"); external != "" {
		data, err := os.ReadFile(external)
		if err != nil {
			t.Fatal(err)
		}
		budget := 1 << 20
		var local localPolicy
		rules, err := local.binaryRules(data, &budget)
		if err != nil || len(rules) != 2 {
			t.Fatalf("external rules: %v", err)
		}
		var domainOK, ipOK bool
		for _, s := range local.groups {
			if s.Site != nil {
				domainOK = s.Site("a.example.org") && !s.Site("badexample.org")
			}
			if s.IP != nil {
				ipOK = s.IP(netip.MustParseAddr("192.0.2.8")) && !s.IP(netip.MustParseAddr("192.0.3.8"))
			}
		}
		if !domainOK || !ipOK {
			t.Fatal("external SRS mismatch")
		}
		t.Log("external SRS domain and prefix matched")
	}
}
func TestRuleSetRemote(t *testing.T) {
	raw := []byte(`{"version":3,"rules":[{"domain":["bad.test"]}]}`)
	count := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/ok.json", 302)
			return
		}
		w.Write(raw)
	}))
	defer server.Close()
	p := &Plan{}
	set := singSet{Type: "remote", Tag: "r", URL: server.URL + "/ok.json", Hash: fmt.Sprintf("%x", sha256.Sum256(raw)), Interval: "5m"}
	if _, _, e := p.remoteSet(set); e == nil {
		t.Fatal("untrusted peer")
	}
	p.remoteClient = server.Client()
	for range 2 {
		body, ext, e := p.remoteSet(set)
		if e != nil || !json.Valid(body) || ext != ".json" {
			t.Fatal(e)
		}
		count++
	}
	if count != 2 || p.received != len(raw) || p.Refresh == 0 {
		t.Fatal("duplicate download")
	}
	set.Hash = "bad"
	if _, _, e := p.remoteSet(set); e == nil {
		t.Fatal("bad hash")
	}
	set.Hash = ""
	set.URL = server.URL + "/redirect"
	if _, _, e := p.remoteSet(set); e == nil {
		t.Fatal("redirect")
	}
}

func TestStandaloneSingProfiles(t *testing.T) {
	dir := t.TempDir()
	raw := `{"inbounds":[
 {"type":"mixed","listen":"127.0.0.1","listen_port":1080,"users":[{"username":"client","password":"secret-123456789"}]},
 {"type":"vless","listen_port":1081,"users":[{"uuid":"ccd265ba-e686-4b7f-bd57-41ae648421b2"}],"transport":{"type":"ws","path":"/v"}},
 {"type":"shadowsocks","listen_port":1082,"method":"aes-128-gcm","password":"secret-123456789"}],
 "route":{"rules":[{"port":53,"action":"hijack-dns"},{"domain_suffix":"blocked.test","action":"reject"}]}}`
	f := fixture(t, dir, "standalone.json", raw)
	p, err := Load(f)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Check(t.Context(), p.File, false); err != nil {
		t.Fatal(err)
	}
	if len(p.File.Nodes) != 3 || p.File.Nodes[0].LocalAuth[1] != "client" || p.File.Nodes[1].WSPath != "/v" || p.File.Nodes[2].DNSCapture == nil || len(p.File.Nodes[0].LocalPolicy) == 0 {
		t.Fatal("missing standalone settings")
	}
	for _, bad := range []string{strings.Replace(raw, "127.0.0.1", "0.0.0.0", 1), strings.Replace(raw, "secret-123456789", "", 1), strings.Replace(raw, "mixed", "tun", 1), strings.Replace(raw, "mixed", "direct", 1)} {
		p, e := Load(fixture(t, dir, "bad.json", bad))
		if e == nil {
			e = service.Check(t.Context(), p.File, false)
		}
		if e == nil {
			t.Fatal("unsafe standalone settings accepted")
		}
	}
	if _, e := loadSing(t, dir, raw); e == nil {
		t.Fatal("panel opened extra listener")
	}
}

func TestMetaLocalListeners(t *testing.T) {
	dir := t.TempDir()
	prefix := "mixed-port: 1080\nsocks-port: 1081\nport: 1082\nauthentication: ['alice:long-test-secret']\n"
	p, e := Load(fixture(t, dir, "admin.yaml", prefix+exampleMeta))
	if e != nil {
		t.Fatal(e)
	}
	if e = service.Check(t.Context(), p.File, false); e != nil {
		t.Fatal(e)
	}
	if len(p.File.Nodes) != 3 || p.File.Nodes[0].Listen != "127.0.0.1:1080" || p.File.Nodes[2].Protocol != "http" || p.File.Nodes[0].LocalAuth[1] != "alice" {
		t.Fatal("local listener mapping")
	}
	for _, invalid := range []string{prefix + "allow-lan: true", prefix + "bind-address: 0.0.0.0", "mixed-port: 7890", strings.Replace(prefix, "1081", "1080", 1)} {
		if _, e = Load(fixture(t, dir, "bad.yaml", invalid)); e == nil {
			t.Fatal("unsafe gateway accepted")
		}
	}
	if new(localPolicy).mihomo(new(Plan), "bad", []byte(prefix+exampleMeta)) == nil {
		t.Fatal("implicit gateway from panel profile")
	}
}
