package desuwa

import (
	"bytes"
	"encoding/json"
	"fmt"
	"google.golang.org/protobuf/encoding/protowire"
	"strings"
	"testing"

	"github.com/DesuwaDev/Desuwa-Core/service"
)

func loadSing(t *testing.T, dir, profile string) (*Plan, error) {
	t.Helper()
	origin := fixture(t, dir, "origin.json", profile)
	conf := fixture(t, dir, "node.json", fmt.Sprintf(`{"Cores":[{"Type":"sb","OriginalPath":%q}],
 "Nodes":[{"Core":"sing-box","ApiKey":"test","NodeID":1,"NodeType":"shadowsocks"}]}`, origin))
	p, err := Load(conf)
	if err != nil {
		return nil, err
	}
	return p, service.Check(t.Context(), p.File, false)
}

func TestSingMigration(t *testing.T) {
	old := `{
 // legacy syntax
 "dns":{"servers":[{"tag":"seed","address":"1.1.1.1"},{"tag":"dns","address":"https://resolver.example/dns-query","address_resolver":"seed"}],"final":"dns","disable_cache":true},
 "outbounds":[{"type":"direct","tag":"wan","domain_strategy":"ipv4_only"},{"type":"block","tag":"deny"}],
 "route":{"rules":[{"domain_suffix":["example.org"],"outbound":"deny"},{"network":["tcp","udp"],"outbound":"wan"}]}}`
	modern := `{
 "dns":{"servers":[{"type":"udp","tag":"seed","server":"1.1.1.1"},{"type":"https","tag":"dns","server":"resolver.example","domain_resolver":"seed","path":"/dns-query"}],"disable_cache":true},
 "outbounds":[{"type":"direct","tag":"wan"}],
 "route":{"default_domain_resolver":{"server":"dns","strategy":"ipv4_only"},"rules":[{"domain_suffix":"example.org","action":"reject"}],"final":"wan"}}`
	var prev []byte
	for _, profile := range []string{old, modern} {
		p, e := loadSing(t, t.TempDir(), profile)
		if e != nil {
			t.Fatal(e)
		}
		n := p.File.Nodes[0]
		if n.DomainStrategy != "ipv4_only" {
			t.Fatal(n.DomainStrategy)
		}
		rules := n.Panel.Link.Rules
		if prev != nil && !bytes.Equal(prev, rules) {
			t.Fatalf("migration changed policy: %s vs %s", prev, rules)
		}
		if !bytes.Contains(rules, []byte("bootstrap")) || !bytes.Contains(rules, []byte("domain:example.org")) {
			t.Fatal("missing rules", string(rules))
		}
		prev = rules
	}
}

func TestSingResolvers(t *testing.T) {
	for _, srv := range []string{
		`{"type":"udp","server":"1.1.1.1","server_port":53}`,
		`{"type":"tcp","server":"2606:4700:4700::1111","server_port":53}`,
		`{"type":"local"}`,
		`{"type":"https","server":"1.1.1.1","path":"/dns-query","server_port":443,"tls":{"enabled":true,"server_name":"dns.example"}}`,
		`{"type":"quic","server":"1.1.1.1","tls":{"server_name":"dns.example"}}`,
		`{"type":"h3","server":"2606:4700:4700::1111"}`,
		`{"type":"tls","server":"1.1.1.1"}`,
		`{"type":"hosts","predefined":{"example.org":["1.1.1.1","8.8.8.8"]}}`,
		`{"address":"local"}`,
		`{"address":"tcp://1.1.1.1:53"}`,
	} {
		if _, e := loadSing(t, t.TempDir(), `{"dns":{"servers":[`+srv+`]}}`); e != nil {
			t.Errorf("%s: %v", srv, e)
		}
	}
	cfg := `{"dns":{"servers":[{"tag":"one","address":"1.1.1.1"},{"tag":"two","type":"tcp","server":"8.8.8.8"}],"rules":[
 {"domain":"never.test","action":"reject"},{"domain_keyword":["abc"],"action":"route","server":"one","timeout":"750ms"}],"final":"one"},
 "route":{"default_domain_resolver":"one","final":"exit"},"outbounds":[{"type":"block"},{"type":"direct","tag":"exit","domain_resolver":"two"}]}`
	p, err := loadSing(t, t.TempDir(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Routes []struct{ Match []string } }
	if json.Unmarshal(p.File.Nodes[0].Panel.Link.Rules, &doc) != nil || len(doc.Routes) != 1 {
		t.Fatal("invalid plan")
	}
	var plan struct{ Servers []json.RawMessage }
	if json.Unmarshal([]byte(doc.Routes[0].Match[1]), &plan) != nil || len(plan.Servers) != 3 {
		t.Fatal("wrong resolver count")
	}
	if !strings.Contains(string(plan.Servers[0]), "reject") || !strings.Contains(string(plan.Servers[1]), "750") || string(plan.Servers[2]) != `"tcp://8.8.8.8"` {
		t.Fatal("wrong server order")
	}
}

func TestSingRoutes(t *testing.T) {
	dir := t.TempDir()
	path := fixture(t, dir, "rules.json", `{"version":3,"rules":[{"domain_keyword":"blocked"}]}`)
	cfg := `{"route":{"rule_set":[{"type":"local","tag":"sites","path":"rules.json"},{"type":"inline","tag":"nets","rules":[{"ip_cidr":"192.0.2.0/24"},{"domain":"example.net"}]}],
 "rules":[{"domain":"allow.test","action":"route","outbound":"wan"},
 {"rule_set":"sites","port":443,"network":"tcp","action":"reject"},
 {"rule_set":"nets","source_port_range":"1024:","network":"udp","action":"reject"},
 {"type":"logical","mode":"and","rules":[{"domain_suffix":".example"},{"ip_version":4,"invert":true}],"action":"reject"}],"final":"wan"},
 "outbounds":[{"tag":"wan","type":"direct"}]}`
	p, e := loadSing(t, dir, cfg)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Join(p.Paths, ",") == "" || !strings.Contains(strings.Join(p.Paths, ","), path) {
		t.Fatal("local rule file not watched")
	}
	var doc struct {
		Rules []singRule `json:"custom_routes"`
	}
	if e = json.Unmarshal(p.File.Nodes[0].Panel.Link.Rules, &doc); e != nil || len(doc.Rules) != 4 || doc.Rules[1].Keyword[0] != "blocked" || doc.Rules[3].Mode != "and" {
		t.Fatal("ordered rules lost", e)
	}
	fixture(t, dir, "rules.json", `{"version":3,"rules":[{"domain_keyword":"updated"}]}`)
	q, e := loadSing(t, dir, cfg)
	if e != nil || !bytes.Contains(q.File.Nodes[0].Panel.Link.Rules, []byte("updated")) {
		t.Fatal("rule-set reload", e)
	}
	for _, profile := range []string{
		`{"route":{"rules":[{"action":"sniff"},{"protocol":"bittorrent","action":"reject"}]}}`,
		`{"dns":{"servers":[{"address":"1.1.1.1","tag":"a"}]},"route":{"rules":[{"action":"resolve","server":"a","strategy":"ipv6_only"},{"ip_is_private":true,"action":"reject"}]}}`,
		`{"outbounds":[{"type":"direct"},{"type":"anytls","tag":"relay","server":"relay.example","server_port":443,"password":"fixture","tls":{"enabled":true}}],"route":{"rules":[{"domain":"example.com","network":"tcp","outbound":"relay"}]}}`,
		`{"route":{"rules":[{"network":"udp","action":"reject"},{"port":443,"outbound":"direct"}],"final":"block"}}`,
	} {
		if _, err := loadSing(t, t.TempDir(), profile); err != nil {
			t.Errorf("%s: %v", profile, err)
		}
	}
}
func TestSingRejectUnsafeMigration(t *testing.T) {
	for _, cfg := range []string{
		`{"route":{"final":"typo"}}`,
		`{"dns":{"final":"typo"}}`,
		`{"dns":{"servers":[{"type":"https","server":"1.1.1.1","tls":{"insecure":true}}]}}`,
		`{"route":{"rules":[{"domain":"example.test","action":"rejet"}]}}`,
		`{"route":{"rules":[{"network":"typo","action":"reject"}]}}`,
		`{"route":{"rules":[{"port_range":"840:10","action":"reject"}]}}`,
		`{"route":{"rules":[{"protocol":"tls","port":80,"action":"reject"}]}}`,
		`{"route":{"rules":[{"ip_cidr":"not-an-ip","action":"reject"}]}}`,
		`{"route":{"rules":[{"rule_set":"missing","action":"reject"}]}}`,
		`{"outbounds":[{"type":"direct","domain_resolver":{"server":"foo","fallbak":"bad"}}]}`,
		`{"outbounds":[{"type":"direct","tag":"a"},{"type":"block","tag":"a"}]}`,
		`{"dns":{"servers":[{"type":"https","tag":"a","server":"a.test","domain_resolver":"b"},{"type":"https","tag":"b","server":"b.test","domain_resolver":"a"}]}}`,
		`{"route":{"rules":[{"type":"logical","mode":"and","rules":[{"outbound":"direct"}],"action":"reject"}]}}`,
		`{"route":{"rules":[{"action":"hijack-dns"}]}}`,
		`{"inbounds":[{"type":"mixed","listen":"::"}]}`,
	} {
		if _, err := loadSing(t, t.TempDir(), cfg); err == nil {
			t.Errorf("accepted %s", cfg)
		}
	}
}

func TestSingGeoAndDial(t *testing.T) {
	dir := t.TempDir()
	field := func(id protowire.Number, b []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, id, protowire.BytesType), b)
	}
	entry := append([]byte{8, 2}, field(2, []byte("example.test"))...)
	data := field(1, append(field(1, []byte("DEMO")), field(2, entry)...))
	fixture(t, dir, "geosite.dat", string(data))
	for _, extra := range []string{"", `"network":"tcp",`} {
		p, e := loadSing(t, dir, `{"outbounds":[{"type":"direct","tcp_fast_open":true}], "route":{"rules":[{`+extra+`"geosite":"demo","action":"reject"}]}}`)
		if e != nil {
			t.Fatal(e)
		}
		n := p.File.Nodes[0]
		set := n.Sets["geosite:demo"]
		if n.FastOpen || !n.DialFastOpen || set.Site == nil || !set.Site("www.example.test") || set.Site("another.test") {
			t.Fatal("local group or TFO direction lost")
		}
	}
}
