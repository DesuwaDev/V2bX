package desuwa

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DesuwaDev/Desuwa-Core/service"
)

func TestLegacyDNSFallback(t *testing.T) {
	const original = `{
      "dns":{"servers":[{"tag":"other","address":"9.9.9.9"},{"tag":"backup","address":"8.8.8.8"},{"tag":"main","address":"1.1.1.1"}],"strategy":"prefer_ipv6"},
      "outbounds":[{"type":"direct","tag":"direct","domain_resolver":{"server":"main","fallback":"backup","strategy":"ipv4_only"}},{"type":"block","tag":"block"}],
      "route":{"rules":[{"ip_is_private":true,"outbound":"block"},{"domain_regex":["example[.]test"],"outbound":"block"},{"outbound":"direct","network":["udp","tcp"]}]},
      "experimental":{"cache_file":{"enabled":true}}
    }`
	dir := t.TempDir()
	origin := fixture(t, dir, "sing.json", original)
	input := fixture(t, dir, "config.json", fmt.Sprintf(`{"Cores":[{"Type":"sing","OriginalPath":%q}],"Nodes":[{"Core":"sing","NodeType":"anytls","NodeID":1,"ApiKey":"test","CertConfig":{"CertMode":"self","CertDomain":"localhost","CertFile":%q,"KeyFile":%q}}]}`, origin, dir+"/cert", dir+"/key"))
	p, err := Load(input)
	if err != nil {
		t.Fatal(err)
	}
	n := p.File.Nodes[0]
	var policy struct {
		Routes []struct {
			Action string
			Match  []string
		}
	}
	if err := json.Unmarshal(n.Panel.Link.Rules, &policy); err != nil {
		t.Fatal(err)
	}
	if len(policy.Routes) != 2 || policy.Routes[0].Action != "block" ||
		!strings.Contains(strings.Join(policy.Routes[0].Match, ","), "regexp:example[.]test") ||
		!strings.Contains(strings.Join(policy.Routes[0].Match, ","), "10.0.0.0/8") {
		t.Fatal("lost local block rules")
	}
	dns := policy.Routes[1]
	if n.DomainStrategy != "ipv4_only" || dns.Action != "dns" || len(dns.Match) != 2 || dns.Match[0] != "main" {
		t.Fatal("lost DNS settings")
	}
	var plan struct {
		Servers       []string
		QueryStrategy string
	}
	if json.Unmarshal([]byte(dns.Match[1]), &plan) != nil || strings.Join(plan.Servers, ",") != "1.1.1.1,8.8.8.8" || plan.QueryStrategy != "UseIPv4" {
		t.Fatal("incorrect resolver order or family", plan)
	}
	if err := p.Certificates(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := service.Check(t.Context(), p.File, false); err != nil {
		t.Fatal(err)
	}
	for _, edit := range [][2]string{
		{`"server":"main"`, `"server":"unknown"`},
		{`"fallback":"backup"`, `"fallback":"unknown"`},
		{`"fallback":"backup"`, `"fallback":"main"`},
		{`"tag":"other"`, `"tag":"backup"`},
		{`"fallback"`, `"fallbak"`},
	} {
		fixture(t, dir, "sing.json", strings.Replace(original, edit[0], edit[1], 1))
		if _, err := Load(input); err == nil {
			t.Errorf("invalid resolver accepted: %s", edit[1])
		}
	}
}

func TestDefaultDirectDNS(t *testing.T) {
	var p localPolicy
	err := p.sing([]byte(`{"dns":{"servers":[{"tag":"b","type":"local"},{"tag":"a","type":"tls","server":"1.1.1.1"}]},"outbounds":[{"type":"direct","domain_resolver":{"server":"a","fallback":"b"}}]}`))
	if err != nil || strings.Join(p.servers, ",") != "tls://1.1.1.1,localhost" {
		t.Fatal(err, p.servers)
	}
}
