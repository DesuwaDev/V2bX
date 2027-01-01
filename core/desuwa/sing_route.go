package desuwa

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/DesuwaDev/Desuwa-Core/service"
)

// Preserve the original grouping. Combining a port, network and domain
// into a flat list of block strings would turn AND into OR.
type singRule struct {
	ResolverID int `json:"resolver_id,omitempty"`
	singDomains
	Type          string           `json:"type,omitempty"`
	Mode          string           `json:"mode,omitempty"`
	Invert        bool             `json:"invert,omitempty"`
	Rules         []singRule       `json:"rules,omitempty"`
	IP            singList[string] `json:"ip_cidr,omitempty"`
	Private       bool             `json:"ip_is_private,omitempty"`
	Version       int              `json:"ip_version,omitempty"`
	Network       singList[string] `json:"network,omitempty"`
	Port          singList[uint16] `json:"port,omitempty"`
	Range         singList[string] `json:"port_range,omitempty"`
	SourceIP      singList[string] `json:"source_ip_cidr,omitempty"`
	SourcePrivate bool             `json:"source_ip_is_private,omitempty"`
	SourcePort    singList[uint16] `json:"source_port,omitempty"`
	SourceRange   singList[string] `json:"source_port_range,omitempty"`
	Protocol      singList[string] `json:"protocol,omitempty"`
	Sets          singList[string] `json:"rule_set,omitempty"`
	GeoSite       singList[string] `json:"geosite,omitempty"`
	GeoIP         singList[string] `json:"geoip,omitempty"`
	Action        string           `json:"action,omitempty"`
	Outbound      string           `json:"outbound,omitempty"`
	Method        string           `json:"method,omitempty"`
	Server        string           `json:"server,omitempty"`
	Strategy      string           `json:"strategy,omitempty"`
	DisableCache  bool             `json:"disable_cache,omitempty"`
	Timeout       string           `json:"timeout,omitempty"`
}
type singSet struct {
	URL                     string `json:"url,omitempty"`
	Hash                    string `json:"sha256,omitempty"`
	Interval                string `json:"update_interval,omitempty"`
	Type, Tag, Format, Path string
	Rules                   []singRule
}
type singRoute struct {
	Final   string
	Default *legacyResolver `json:"default_domain_resolver"`
	Rules   singList[singRule]
	Sets    singList[singSet] `json:"rule_set"`
}
type singDirect struct {
	Type, Tag string
	Resolver  *legacyResolver `json:"domain_resolver"`
	Strategy  string          `json:"domain_strategy"`
	FastOpen  bool            `json:"tcp_fast_open"`
}
type singProfile struct {
	DNS          legacyDNS
	Outbounds    singList[json.RawMessage]
	Route        singRoute
	Log          json.RawMessage
	Experimental struct {
		Cache   json.RawMessage `json:"cache_file"`
		Control ControlOptions  `json:"clash_api"`
	}
	NTP *struct {
		Enabled bool
		Server  string
		Port    uint16 `json:"server_port"`
	}
	Inbounds, Endpoints, Services []json.RawMessage
}

func (r singRule) simple() bool {
	return !r.Invert && r.Version == 0 && !r.SourcePrivate && len(r.SourceIP)+len(r.SourcePort)+len(r.SourceRange)+len(r.Range)+len(r.Port)+len(r.Sets)+len(r.Rules) == 0 && r.Type != "logical" && r.Mode == ""
}
func (r singRule) anyDest() bool {
	return r.simple() && !r.Private && len(r.IP)+len(r.Domain)+len(r.Keyword)+len(r.Regex)+len(r.Suffix)+len(r.Protocol)+len(r.GeoIP)+len(r.GeoSite) == 0
}
func (r singRule) all() bool {
	return r.anyDest() && (len(r.Network) == 0 || len(r.Network) == 2 && (r.Network[0] == "tcp" && r.Network[1] == "udp" || r.Network[0] == "udp" && r.Network[1] == "tcp"))
}

func (l *localPolicy) readSingSets(p *Plan, path string, sets []singSet) (map[string][]singRule, error) {
	out := map[string][]singRule{}
	if len(sets) > 64 {
		return nil, errors.New("too many rule sets")
	}
	size, budget := 0, 8<<20
	for _, set := range sets {
		if set.Type != "remote" && (set.URL != "" || set.Interval != "" || set.Hash != "") {
			return nil, errRemote
		}
		if set.Tag == "" || out[set.Tag] != nil {
			return nil, errors.New("empty or duplicate rule-set tag")
		}
		switch set.Type {
		case "inline", "":
			if set.Path != "" || set.Format != "" {
				return nil, errors.New("inline rule set requires rules")
			}
		case "local", "remote":
			if len(set.Rules) > 0 {
				return nil, errors.New("external set cannot specify inline rules")
			}
			var data []byte
			var ext string
			var e error
			if set.Type == "remote" {
				if set.Path != "" {
					return nil, errRemote
				}
				data, ext, e = p.remoteSet(set)
			} else {
				if set.Path == "" {
					return nil, errors.New("missing rule set path")
				}
				file := set.Path
				if !filepath.IsAbs(file) {
					file = filepath.Join(filepath.Dir(path), file)
				}
				data, e = p.read(file)
				ext = filepath.Ext(file)
			}
			if e != nil {
				return nil, e
			}
			size += len(data)
			if size > 8<<20 {
				return nil, errors.New("rule-set input too large")
			}
			if set.Format == "binary" || set.Format == "" && ext == ".srs" {
				set.Rules, e = l.binaryRules(data, &budget)
				if e != nil {
					return nil, e
				}
				break
			}
			if set.Format != "source" && !(set.Format == "" && ext == ".json") {
				return nil, errors.New("expected source or binary rule set")
			}
			var doc struct {
				Version int
				Rules   []singRule
			}
			if e = decode(data, &doc, true); e != nil {
				return nil, e
			}
			if doc.Version < 1 || doc.Version > 5 {
				return nil, errors.New("unsupported rule-set version")
			}
			set.Rules = doc.Rules
		default:
			return nil, errors.New("unknown rule set type")
		}
		if len(set.Rules) == 0 || len(set.Rules) > 256 {
			return nil, errors.New("invalid rule-set size")
		}
		out[set.Tag] = set.Rules
	}
	return out, nil
}

// Expand only bounded, headless source rules. Never open a path from
// a remote panel and never allow a named set to reference another set.
func (r *singRule) expand(sets map[string][]singRule, depth int, budget *int) error {
	if r.ResolverID != 0 {
		return errors.New("resolver_id is reserved")
	}
	if depth > 8 || *budget <= 0 {
		return errors.New("rule tree too large")
	}
	*budget--
	if depth > 0 && (r.Action != "" || r.Outbound != "" || r.Method != "" || r.Server != "" || r.Strategy != "" || r.DisableCache || r.Timeout != "" || len(r.Protocol) > 0) {
		return errors.New("logical subrules must be headless")
	}
	switch r.Type {
	case "", "default", "field":
		if len(r.Rules) > 0 || r.Mode != "" {
			return errors.New("rules or mode requires logical type")
		}
		r.Type = ""
	case "logical":
		if len(r.Sets) > 0 || len(r.Rules) == 0 || r.Mode != "and" && r.Mode != "or" {
			return errors.New("invalid logical rule")
		}
	default:
		return errors.New("unknown sing rule type")
	}
	var groups []string
	for _, geo := range r.GeoIP {
		if strings.EqualFold(geo, "private") {
			r.Private = true
		} else {
			groups = append(groups, geo)
		}
	}
	r.GeoIP = groups
	for i := range r.Rules {
		if err := r.Rules[i].expand(sets, depth+1, budget); err != nil {
			return err
		}
	}
	if len(r.Sets) == 0 {
		return nil
	}
	var group []singRule
	for _, tag := range r.Sets {
		raw, ok := sets[tag]
		if !ok {
			return errors.New("unknown or recursive rule-set tag")
		}
		for _, item := range raw {
			if e := item.expand(nil, depth+2, budget); e != nil {
				return e
			}
			group = append(group, item)
		}
	}
	r.Sets = nil
	if len(group) == 1 && group[0].Type == "" && !group[0].Invert {
		q := group[0]
		if q.Version != 0 && r.Version != 0 && q.Version != r.Version {
			return errors.New("conflicting IP versions")
		}
		if r.Version == 0 {
			r.Version = q.Version
		}
		r.Private = r.Private || q.Private
		r.SourcePrivate = r.SourcePrivate || q.SourcePrivate
		r.IP = append(r.IP, q.IP...)
		r.GeoIP = append(r.GeoIP, q.GeoIP...)
		r.GeoSite = append(r.GeoSite, q.GeoSite...)
		r.Domain = append(r.Domain, q.Domain...)
		r.Suffix = append(r.Suffix, q.Suffix...)
		r.Keyword = append(r.Keyword, q.Keyword...)
		r.Regex = append(r.Regex, q.Regex...)
		r.Port = append(r.Port, q.Port...)
		r.Range = append(r.Range, q.Range...)
		r.SourceIP = append(r.SourceIP, q.SourceIP...)
		r.SourcePort = append(r.SourcePort, q.SourcePort...)
		r.SourceRange = append(r.SourceRange, q.SourceRange...)
		if len(q.Network) > 0 && len(r.Network) > 0 {
			return errors.New("overlapping network selectors in rule set")
		}
		r.Network = append(r.Network, q.Network...)
		return nil
	}
	outer := *r
	outer.Invert = false
	outer.Action = ""
	outer.Outbound = ""
	outer.Method = ""
	*r = singRule{Type: "logical", Mode: "and", Action: r.Action, Outbound: r.Outbound, Method: r.Method, Invert: r.Invert, Rules: []singRule{outer, {Type: "logical", Mode: "or", Rules: group}}}
	return nil
}

func (l *localPolicy) sing(data []byte) error { return l.singFile(&Plan{}, "", data) }
func (l *localPolicy) singFile(p *Plan, path string, data []byte) error {
	var s singProfile
	if err := decode(data, &s, true); err != nil {
		return err
	}
	return l.compileSing(p, path, s)
}
func (l *localPolicy) compileSing(p *Plan, path string, s singProfile) error {
	if s.Experimental.Control != (ControlOptions{}) {
		return errors.New("controller requires standalone mode")
	}
	if len(s.Inbounds)+len(s.Endpoints)+len(s.Services) > 0 || s.NTP != nil && s.NTP.Enabled {
		return errors.New("standalone sing listeners, endpoints, services or NTP require separate configuration")
	}
	if err := l.strategy(s.DNS.Strategy); err != nil {
		return err
	}
	sets, err := l.readSingSets(p, path, s.Route.Sets)
	if err != nil {
		return fmt.Errorf("route.rule_set: %w", err)
	}
	names := map[string]string{"direct": "direct", "block": "block"}
	direct := map[string]singDirect{}
	declared := map[string]bool{}
	final := s.Route.Final
	if len(s.Outbounds) > 128 || len(s.Route.Rules) > 256 {
		return errors.New("too many outbounds or rules")
	}
	for i, raw := range s.Outbounds {
		var meta struct{ Type, Tag string }
		if err := json.Unmarshal(raw, &meta); err != nil {
			return errors.New("invalid outbound")
		}
		tag := meta.Tag
		if tag == "" {
			tag = meta.Type
		}
		if tag == "" || tag == "_desuwa_dns" || declared[tag] {
			return fmt.Errorf("outbounds[%d]: duplicate or empty tag", i)
		}
		declared[tag] = true
		if final == "" && i == 0 {
			final = tag
		}
		switch meta.Type {
		case "direct", "freedom":
			var d singDirect
			if err := decode(raw, &d, true); err != nil {
				return fmt.Errorf("outbounds[%d]: %w", i, err)
			}
			direct[tag] = d
			names[tag] = "direct"
		case "dns":
			if err := decode(raw, &meta, true); err != nil {
				return err
			}
			names[tag] = "_desuwa_dns"
		case "selector", "urltest", "fallback", "load-balance":
			var group service.Group
			if err := decode(raw, &group, true); err != nil {
				return err
			}
			if group.Validate() != nil || tag == "direct" || tag == "block" {
				return errors.New("invalid proxy group")
			}
			names[tag] = tag
			l.hops = append(l.hops, raw)
		case "block", "blackhole":
			if err := decode(raw, &meta, true); err != nil {
				return err
			}
			names[tag] = "block"
		default:
			var hop struct {
				service.Outbound
				Tag string
			}
			if err := decode(raw, &hop, true); err != nil {
				return fmt.Errorf("outbounds[%d]: %w", i, err)
			}
			if hop.Tag == "" || tag == "direct" || tag == "block" {
				return errors.New("proxy requires a unique non-reserved tag")
			}
			if _, e := hop.Build(); e != nil {
				return fmt.Errorf("outbounds[%d]: unsupported proxy configuration", i)
			}
			names[tag] = tag
			l.hops = append(l.hops, raw)
		}
	}
	if final == "" {
		final = "direct"
	}
	if names[final] == "_desuwa_dns" {
		return errors.New("DNS outbound needs an explicit DNS route")
	}
	for i, raw := range l.hops {
		var info struct{ Type string }
		json.Unmarshal(raw, &info)
		switch info.Type {
		case "selector", "urltest", "fallback", "load-balance":
			var group service.Group
			if err := decode(raw, &group, true); err != nil {
				return err
			}
			for j, k := range group.Outbounds {
				if names[k] == "" || names[k] == "_desuwa_dns" {
					return errors.New("unknown or invalid proxy group member")
				}
				if d, ok := direct[k]; ok && (d.Resolver != nil || d.Strategy != "" || d.FastOpen) {
					return errors.New("per-member DNS and fast open require direct route")
				}
				group.Outbounds[j] = names[k]
			}
			if group.Default != "" {
				group.Default = names[group.Default]
			}
			l.hops[i], _ = json.Marshal(group)
		}
	}
	if names[final] == "" {
		return errors.New("route.final: unknown outbound")
	}
	var resolver legacyResolver
	if s.Route.Default != nil {
		resolver = *s.Route.Default
	}
	var selected *legacyResolver
	var choices []legacyResolver
	distinct := false
	var resolve *legacyResolver
	use := func(tag string) error {
		if names[tag] != "direct" {
			return nil
		}
		d := direct[tag]
		choice := resolver
		if d.Resolver != nil {
			choice = *d.Resolver
		}
		if choice.Strategy == "" {
			choice.Strategy = d.Strategy
		}
		if selected != nil && *selected != choice {
			distinct = true
		}
		choices = append(choices, choice)
		selected = &choice
		l.fastOpen = l.fastOpen || d.FastOpen
		return nil
	}
	budget := 1024
	var rules []singRule
	terminal := false
	sniff := false
	protocol := false
	for i, r := range s.Route.Rules {
		if terminal {
			return fmt.Errorf("route.rules[%d]: unreachable after unconditional rule", i)
		}
		if err := r.expand(sets, 0, &budget); err != nil {
			return fmt.Errorf("route.rules[%d]: %w", i, err)
		}
		if r.Action != "resolve" && (r.Server != "" || r.Strategy != "" || r.DisableCache || r.Timeout != "") {
			return errors.New("resolver options require resolve action")
		}
		if r.Action != "reject" && r.Method != "" {
			return errors.New("method requires reject action")
		}
		switch r.Action {
		case "hijack-dns":
			if len(rules) > 0 {
				return errors.New("put DNS hijack before forwarding rules")
			}
			if err := l.intercept(r); err != nil {
				return err
			}
			protocol = true
			continue
		case "sniff":
			if !r.all() || r.Outbound != "" || len(rules) > 0 {
				return errors.New("conditional sniff requires explicit migration")
			}
			sniff = true
			continue
		case "resolve":
			if !r.all() || r.Outbound != "" || len(rules) > 0 || resolve != nil {
				return errors.New("conditional resolve requires explicit migration")
			}
			resolve = &legacyResolver{Server: r.Server, Strategy: r.Strategy, DisableCache: r.DisableCache, Timeout: r.Timeout}
			continue
		case "reject":
			if r.Outbound != "" || r.Method != "" && r.Method != "default" && r.Method != "drop" {
				return errors.New("invalid reject action")
			}
			r.Outbound = "block"
			r.Method = ""
		case "", "route":
			if names[r.Outbound] == "" {
				return fmt.Errorf("route.rules[%d]: unknown outbound", i)
			}
			if names[r.Outbound] == "_desuwa_dns" {
				if len(rules) > 0 {
					return errors.New("put DNS outbound before forwarding rules")
				}
				r.Outbound = ""
				if err := l.intercept(r); err != nil {
					return err
				}
				protocol = true
				continue
			}
			if err := use(r.Outbound); err != nil {
				return err
			}
			r.Outbound = names[r.Outbound]
			if r.Outbound == "direct" {
				r.ResolverID = len(choices)
			}
		default:
			return fmt.Errorf("route.rules[%d]: unsupported action", i)
		}
		r.Action = ""
		if len(r.Protocol) > 0 {
			protos := r.Protocol
			r.Protocol = nil
			if !r.all() || r.Outbound != "block" || len(rules) > 0 {
				return errors.New("protocol blocks must precede conditional routes and have no additional selectors")
			}
			for _, v := range protos {
				l.blocks = append(l.blocks, "protocol:"+v)
			}
			protocol = true
			continue
		}
		if r.all() {
			terminal = true
			if r.Outbound == "direct" && !distinct {
				break
			}
		}
		rules = append(rules, r)
	}
	if sniff && !protocol {
		return errors.New("sniff requires a supported protocol block")
	}
	if !terminal {
		if err := use(final); err != nil {
			return err
		}
		if names[final] != "direct" {
			rules = append(rules, singRule{Outbound: names[final]})
		} else if distinct {
			rules = append(rules, singRule{Outbound: "direct", ResolverID: len(choices)})
		}
	}
	if err := l.prepareFake(&s.DNS); err != nil {
		return err
	}
	if distinct {
		if resolve != nil {
			return errors.New("global resolve conflicts with per-route resolvers")
		}
		if err := l.branchDNS(s.DNS, choices, rules); err != nil {
			return err
		}
	} else {
		for i := range rules {
			rules[i].ResolverID = 0
		}
		if selected != nil {
			resolver = *selected
		}
	}
	if resolve != nil {
		if resolve.Server != "" {
			resolver.Server = resolve.Server
			resolver.Fallback = ""
		}
		if resolve.Strategy != "" {
			resolver.Strategy = resolve.Strategy
		}
		if resolve.Timeout != "" {
			resolver.Timeout = resolve.Timeout
		}
		resolver.DisableCache = resolver.DisableCache || resolve.DisableCache
	}
	if err := l.strategy(resolver.Strategy); err != nil {
		return err
	}
	if err := s.DNS.compile(l, resolver); err != nil {
		return fmt.Errorf("dns: %w", err)
	}
	for _, rule := range rules {
		if e := l.bindGeo(p, filepath.Dir(path), rule); e != nil {
			return e
		}
	}
	// Keep the existing pre-resolution block path for simple legacy profiles.
	// It avoids a DNS query for a blocked name and keeps parallel dual-stack dialing.
	flat := len(l.hops) == 0
	for _, r := range rules {
		if !r.simple() || r.Outbound != "block" || len(r.Network) != 0 || r.anyDest() {
			flat = false
			break
		}
	}
	if !flat {
		if len(rules) > 256 {
			return errors.New("too many compiled routes")
		}
		if len(rules) == 0 && len(l.hops) > 0 {
			return errors.New("unused proxy outbound")
		}
		l.custom = rules
		return nil
	}
	for _, r := range rules {
		if r.Private {
			l.blocks = append(l.blocks, "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "fc00::/7", "::1/128")
		}
		for _, name := range r.GeoIP {
			l.blocks = append(l.blocks, "geoip:"+strings.ToLower(name))
		}
		for _, name := range r.GeoSite {
			l.blocks = append(l.blocks, "geosite:"+strings.ToLower(name))
		}
		for _, item := range r.IP {
			if _, err := netip.ParsePrefix(item); err != nil {
				if _, err = netip.ParseAddr(item); err != nil {
					return errors.New("invalid ip_cidr")
				}
			}
			l.blocks = append(l.blocks, item)
		}
		patterns, e := r.patterns()
		if e != nil {
			return e
		}
		l.blocks = append(l.blocks, patterns...)
	}
	return nil
}

// Geo groups come only from local data or the explicitly configured
// route_sets. File names are fixed; labels never select a filesystem path.
func (l *localPolicy) bindGeo(p *Plan, dir string, r singRule) error {
	for _, sub := range r.Rules {
		if err := l.bindGeo(p, dir, sub); err != nil {
			return err
		}
	}
	for _, group := range []struct {
		kind   string
		labels []string
	}{{"geoip", r.GeoIP}, {"geosite", r.GeoSite}} {
		for _, label := range group.labels {
			if label == "" || len(label) > 64 || strings.ContainsAny(label, "/:") {
				return errors.New("invalid Geo label")
			}
			key := group.kind + ":" + strings.ToLower(label)
			if _, ok := l.groups[key]; ok {
				continue
			}
			if len(l.groups) >= 64 {
				return errors.New("too many Geo groups")
			}
			if _, err := os.Stat(filepath.Join(dir, group.kind+".dat")); os.IsNotExist(err) {
				continue
			}
			m, err := p.matcher(dir, key)
			if err != nil {
				return fmt.Errorf("local %s: %w", group.kind, err)
			}
			if l.groups == nil {
				l.groups = service.RouteSets{}
			}
			if group.kind == "geoip" {
				l.groups[key] = service.RouteSet{IP: func(a netip.Addr) bool { return m("", a) }}
			} else {
				l.groups[key] = service.RouteSet{Site: func(name string) bool { return m(name, netip.Addr{}) }}
			}
		}
	}
	return nil
}
