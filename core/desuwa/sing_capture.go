package desuwa

import (
	"errors"
	"strings"

	"github.com/DesuwaDev/Desuwa-Core/service"
)

// DNS interception only runs on authenticated streams. It never opens a
// recursive DNS listener or changes host routing.
func (l *localPolicy) intercept(r singRule) error {
	if len(r.Port) == 1 && r.Port[0] == 53 {
		r.Port = nil
	} else if len(r.Protocol) != 1 || r.Protocol[0] != "dns" {
		return errors.New("hijack-dns requires protocol dns or port 53")
	}
	if len(r.Protocol) == 1 && r.Protocol[0] == "dns" {
		r.Protocol = nil
	}
	if !r.anyDest() || r.Outbound != "" {
		return errors.New("unsupported hijack-dns conditions")
	}
	if l.capture == nil {
		l.capture = &service.DNSCapture{}
	}
	if len(r.Network) == 0 {
		r.Network = []string{"tcp", "udp"}
	}
	for _, n := range r.Network {
		switch n {
		case "tcp":
			l.capture.TCP = true
		case "udp":
			l.capture.UDP = true
		default:
			return errors.New("invalid DNS capture network")
		}
	}
	return nil
}

type fakeRanges struct {
	Enabled bool
	V4      string `json:"inet4_range"`
	V6      string `json:"inet6_range"`
}

func (l *localPolicy) prepareFake(d *legacyDNS) error {
	fake := d.FakeIP
	tag := ""
	found := false
	var keep []singServer
	for _, s := range d.Servers {
		if s.Type != "fakeip" && s.Address != "fakeip" && s.Address != "fakeip://" {
			if s.V4 != "" || s.V6 != "" {
				return errors.New("fake ranges on normal DNS server")
			}
			keep = append(keep, s)
			continue
		}
		if found || s.Tag == "" || s.Server != "" || s.Port != 0 || s.Resolver != nil || s.TLS != nil || s.Detour != "" || s.Strategy != "" || s.Path != "" || s.AddressResolver != "" || s.AddressStrategy != "" || s.DomainStrategy != "" || len(s.Predefined) > 0 || s.Type != "" && s.Address != "" {
			return errors.New("invalid fakeip DNS server")
		}
		found = true
		tag = s.Tag
		if s.Type == "fakeip" {
			if fake.Enabled {
				return errors.New("duplicate fakeip settings")
			}
			fake = fakeRanges{true, s.V4, s.V6}
		}
	}
	if !found {
		if fake.Enabled {
			return errors.New("fakeip requires a DNS server and capture")
		}
		for _, rule := range d.Rules {
			if len(rule.QueryType) != 0 {
				return errors.New("query_type needs a fakeip server")
			}
		}
		return nil
	}
	if !fake.Enabled || l.capture == nil {
		return errors.New("fakeip requires DNS hijack")
	}
	for _, s := range keep {
		if s.Tag == tag {
			return errors.New("duplicate fakeip tag")
		}
	}
	d.Servers = keep
	if d.Final == tag {
		d.Final = ""
	} else {
		if len(d.Rules) == 0 || d.Rules[0].Server != tag {
			return errors.New("fakeip must be final or the first A/AAAA rule")
		}
		r := d.Rules[0]
		if len(r.Outbound)+len(r.Domain)+len(r.Suffix)+len(r.Regex)+len(r.Keyword) != 0 || r.Action != "" && r.Action != "route" || r.Method != "" || r.Timeout != "" || r.Strategy != "" || r.DisableCache {
			return errors.New("unsupported fakeip rule options")
		}
		if len(r.QueryType) > 0 {
			var a, aaaa bool
			for _, kind := range r.QueryType {
				switch strings.ToUpper(kind) {
				case "A":
					a = true
				case "AAAA":
					aaaa = true
				default:
					return errors.New("unsupported fakeip query type")
				}
			}
			if !a && !aaaa {
				return errors.New("empty fakeip types")
			}
			if a && fake.V4 == "" {
				fake.V4 = "198.18.0.0/15"
			}
			if aaaa && fake.V6 == "" {
				fake.V6 = "fc00::/18"
			}
			if !a {
				fake.V4 = ""
			}
			if !aaaa {
				fake.V6 = ""
			}
		}
		d.Rules = d.Rules[1:]
	}
	for _, r := range d.Rules {
		if len(r.QueryType) > 0 || r.Server == tag {
			return errors.New("unsupported additional query type or fakeip selector")
		}
	}
	if fake.V4 == "" && fake.V6 == "" {
		fake.V4 = "198.18.0.0/15"
		fake.V6 = "fc00::/18"
	}
	l.capture.IPv4 = fake.V4
	l.capture.IPv6 = fake.V6
	return nil
}

func (l *localPolicy) branchDNS(d legacyDNS, choices []legacyResolver, rules []singRule) error {
	seen := map[legacyResolver]int{}
	for i := range rules {
		if rules[i].ResolverID == 0 {
			continue
		}
		resolver := choices[rules[i].ResolverID-1]
		if resolver == (legacyResolver{}) {
			rules[i].ResolverID = 0
			continue
		}
		id := seen[resolver]
		if id == 0 {
			if len(seen) >= 16 {
				return errors.New("too many branch DNS plans")
			}
			branch := localPolicy{}
			if err := branch.strategy(resolver.Strategy); err != nil {
				return err
			}
			if branch.family == "prefer_ipv4" || branch.family == "prefer_ipv6" {
				return errors.New("use a global preference with per-route servers")
			}
			if len(d.Servers) == 0 {
				d.Servers = []singServer{{Type: "local"}}
			}
			if err := d.compile(&branch, resolver); err != nil {
				return err
			}
			plan, err := branch.singPlan()
			if err != nil {
				return err
			}
			l.branches = append(l.branches, plan)
			id = len(l.branches)
			seen[resolver] = id
		}
		rules[i].ResolverID = id
	}
	return nil
}
