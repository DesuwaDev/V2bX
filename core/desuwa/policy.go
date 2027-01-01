package desuwa

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/DesuwaDev/Desuwa-Core/service"
	"strings"
)

type localPolicy struct {
	capture  *service.DNSCapture
	branches []string
	blocks   []string
	dns      string
	family   string
	resolver *legacyResolver
	servers  []string
	plan     singDNSPlan
	groups   service.RouteSets
	custom   []singRule
	hops     []json.RawMessage
	fastOpen bool
}

func (l *localPolicy) strategy(v string) error {
	switch strings.ToLower(v) {
	case "", "asis", "useip", "as_is":
		return nil
	case "ipv4_only", "useipv4", "useip4":
		l.family = "ipv4_only"
	case "ipv6_only", "useipv6", "useip6":
		l.family = "ipv6_only"
	case "prefer_ipv4", "useipv4v6":
		l.family = "prefer_ipv4"
	case "prefer_ipv6", "useipv6v4":
		l.family = "prefer_ipv6"
	default:
		return errors.New("unknown DNS address family")
	}
	return nil
}
func (p *Plan) policy(n *service.Node, c *profile, o options) error {
	l := localPolicy{family: n.DomainStrategy}
	if c != nil {
		if c.NTP.Enable {
			return errors.New("NTP requires an external time service")
		}
		if c.InboundConfigPath != "" {
			return errors.New("custom inbound files require explicit authenticated Nodes")
		}
		if c.XrayConnectionConfig != nil && c.XrayConnectionConfig.ConnIdle > 0 {
			n.Idle = int(c.XrayConnectionConfig.ConnIdle)
		}
		if c.OriginalPath != "" {
			data, e := p.read(c.OriginalPath)
			if e != nil {
				return e
			}
			load := l.singFile
			if c.Type == "mihomo" {
				load = l.mihomo
			}
			if e = load(p, c.OriginalPath, data); e != nil {
				return fmt.Errorf("OriginalPath: %w", e)
			}
		}
		if c.RouteConfigPath != "" || c.OutboundConfigPath != "" {
			if e := p.xray(&l, c); e != nil {
				return fmt.Errorf("local Xray rules: %w", e)
			}
		}
		if c.DnsConfigPath != "" {
			data, e := p.read(c.DnsConfigPath)
			if e != nil {
				return e
			}
			var plan json.RawMessage
			if e = decode(data, &plan, true); e != nil {
				return e
			}
			l.dns = string(plan)
		}
	}
	if o.RuleListPath != "" {
		b, e := p.read(o.RuleListPath)
		if e != nil {
			return e
		}
		for _, line := range strings.Split(string(b), "\n") {
			s := strings.TrimSpace(line)
			if s != "" && !strings.HasPrefix(s, "#") {
				l.blocks = append(l.blocks, s)
			}
		}
	}
	if o.Hysteria2ConfigPath != "" {
		if n.Protocol != "hysteria2" {
			return errors.New("Hysteria2ConfigPath requires Hysteria2")
		}
		if e := p.hy2(n, o.Hysteria2ConfigPath); e != nil {
			return e
		}
	}
	if e := l.strategy(o.DNSType); e != nil {
		return e
	}
	if e := l.strategy(o.DomainStrategy); e != nil {
		return e
	}
	switch o.OutboundFamily {
	case "", "auto":
	case "ipv4":
		l.family = "ipv4_only"
		n.Deny = append(n.Deny, "::/0")
	case "ipv6":
		l.family = "ipv6_only"
		n.Deny = append(n.Deny, "0.0.0.0/0")
	default:
		return errors.New("OutboundFamily must be auto, ipv4 or ipv6")
	}
	return l.apply(n)
}
func (l *localPolicy) apply(n *service.Node) error {
	n.DomainStrategy = l.family
	if l.capture != nil {
		if n.DNSCapture != nil {
			return errors.New("conflicting DNS capture options")
		}
		n.DNSCapture = l.capture
	}
	if len(l.branches) > 0 && l.dns != "" {
		return errors.New("DnsConfigPath conflicts with per-route DNS")
	}
	n.ResolverPlans = l.branches
	n.DialFastOpen = l.fastOpen
	if len(l.groups) > 0 {
		n.Sets = l.groups
	}
	var records []any
	if len(l.blocks) > 0 {
		records = append(records, map[string]any{"action": "block", "match": l.blocks})
	}
	if l.dns == "" && len(l.servers) != 0 {
		var e error
		l.dns, e = l.singPlan()
		if e != nil {
			return e
		}
	}
	if l.dns != "" {
		records = append(records, map[string]any{"action": "dns", "match": []string{"main", l.dns}})
	}
	if len(records) > 0 || len(l.custom) > 0 {
		policy := map[string]any{"routes": records}
		if len(l.custom) > 0 {
			policy["custom_routes"] = l.custom
		}
		if len(l.hops) > 0 {
			policy["custom_outbounds"] = l.hops
		}
		b, e := json.Marshal(policy)
		if e != nil {
			return e
		}
		if n.Panel == nil {
			n.LocalPolicy = b
		} else {
			n.Panel.Link.Rules = b
		}
	}
	return nil
}

type outbound struct {
	Type, Protocol, Tag string
	Settings            struct{ DomainStrategy string }
	Resolver            legacyResolver `json:"domain_resolver"`
}
type match struct {
	Type, Outbound, OutboundTag string
	Network                     json.RawMessage
	IP, Domain, Protocol        []string
	Private                     bool     `json:"ip_is_private"`
	Regex                       []string `json:"domain_regex"`
	Suffix                      []string `json:"domain_suffix"`
	CIDR                        []string `json:"ip_cidr"`
}

func (l *localPolicy) routes(out []outbound, rules []match) error {
	targets := map[string]outbound{"direct": {Type: "direct"}, "block": {Type: "block"}}
	for _, v := range out {
		if v.Protocol != "" {
			v.Type = v.Protocol
		}
		switch v.Type {
		case "block", "blackhole", "direct", "freedom":
		default:
			return errors.New("unsupported legacy outbound, use custom_outbounds on XBoard")
		}
		if v.Tag == "" {
			v.Tag = v.Type
		}
		targets[v.Tag] = v
	}
	for i, r := range rules {
		if r.Type != "" && r.Type != "field" {
			return errors.New("unsupported legacy rule type")
		}
		tag := r.OutboundTag
		if tag == "" {
			tag = r.Outbound
		}
		dst, ok := targets[tag]
		if !ok {
			return errors.New("unknown outbound tag")
		}
		if dst.Type == "direct" || dst.Type == "freedom" {
			if len(r.IP)+len(r.CIDR)+len(r.Regex)+len(r.Domain)+len(r.Protocol)+len(r.Suffix) != 0 || r.Private || i != len(rules)-1 {
				return errors.New("conditional direct route needs explicit migration")
			}
			if e := l.strategy(dst.Settings.DomainStrategy); e != nil {
				return e
			}
			l.resolver = &dst.Resolver
			if e := l.strategy(dst.Resolver.Strategy); e != nil {
				return e
			}
			continue
		}
		if len(r.Network) > 0 {
			return errors.New("network-scoped block needs explicit migration")
		}
		if !r.Private && len(r.IP)+len(r.CIDR)+len(r.Regex)+len(r.Domain)+len(r.Protocol)+len(r.Suffix) == 0 {
			return errors.New("empty block rule")
		}
		for _, ip := range append(r.IP, r.CIDR...) {
			if ip != "geoip:private" {
				l.blocks = append(l.blocks, ip)
			} else {
				r.Private = true
			}
		}
		if r.Private {
			l.blocks = append(l.blocks, "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "fc00::/7", "::1/128")
		}
		for _, s := range r.Regex {
			l.blocks = append(l.blocks, "regexp:"+s)
		}
		for _, s := range r.Protocol {
			l.blocks = append(l.blocks, "protocol:"+s)
		}
		for _, s := range r.Suffix {
			l.blocks = append(l.blocks, "domain:"+strings.TrimPrefix(s, "."))
		}
		for _, s := range r.Domain {
			if !strings.Contains(s, ":") {
				if r.OutboundTag != "" {
					s = "keyword:" + s
				} else {
					s = "full:" + s
				}
			}
			l.blocks = append(l.blocks, s)
		}
	}
	return nil
}
func (p *Plan) xray(l *localPolicy, c *profile) error {
	var out []outbound
	var route struct {
		DomainStrategy string
		Rules          []match
	}
	if c.OutboundConfigPath != "" {
		data, e := p.read(c.OutboundConfigPath)
		if e != nil {
			return e
		}
		if e = decode(data, &out, true); e != nil {
			return e
		}
	}
	if c.RouteConfigPath != "" {
		data, e := p.read(c.RouteConfigPath)
		if e != nil {
			return e
		}
		if e = decode(data, &route, true); e != nil {
			return e
		}
	}
	return l.routes(out, route.Rules)
}
