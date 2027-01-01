package desuwa

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Sing accepts one scalar in place of a list. Keep nested object validation
// strict even when a field implements UnmarshalJSON.
type singList[T any] []T

func (l *singList[T]) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return errors.New("null list")
	}
	if b[0] != '[' {
		b = append(append([]byte{'['}, b...), ']')
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode((*[]T)(l))
}

type legacyResolver struct {
	Server, Fallback, Strategy string
	DisableCache               bool `json:"disable_cache"`
	Timeout                    string
}

func (r *legacyResolver) UnmarshalJSON(data []byte) error {
	type object legacyResolver
	if data[0] == '"' {
		if err := json.Unmarshal(data, &r.Server); err != nil || r.Server == "" {
			return errors.New("empty resolver tag")
		}
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if data[0] != '{' {
		return errors.New("invalid resolver")
	}
	return d.Decode((*object)(r))
}

type singServer struct {
	V4                                                 string `json:"inet4_range"`
	V6                                                 string `json:"inet6_range"`
	Type, Tag, Address, Server, Strategy, Path, Detour string
	Port                                               uint16          `json:"server_port"`
	AddressResolver                                    string          `json:"address_resolver"`
	AddressStrategy                                    string          `json:"address_strategy"`
	DomainStrategy                                     string          `json:"domain_strategy"`
	Resolver                                           *legacyResolver `json:"domain_resolver"`
	TLS                                                *struct {
		Enabled *bool
		Name    string `json:"server_name"`
	}
	Predefined map[string]singList[netip.Addr]
}
type singDomains struct {
	Domain  singList[string] `json:"domain,omitempty"`
	Suffix  singList[string] `json:"domain_suffix,omitempty"`
	Keyword singList[string] `json:"domain_keyword,omitempty"`
	Regex   singList[string] `json:"domain_regex,omitempty"`
}
type singDNSRule struct {
	QueryType singList[string] `json:"query_type"`
	singDomains
	Outbound                                  singList[string]
	Server, Action, Strategy, Timeout, Method string
	DisableCache                              bool `json:"disable_cache"`
}
type legacyDNS struct {
	FakeIP                   fakeRanges `json:"fakeip"`
	Servers                  singList[singServer]
	Strategy, Final, Timeout string
	Rules                    singList[singDNSRule]
	DisableCache             bool `json:"disable_cache"`
	DisableExpire            bool `json:"disable_expire"`
	IndependentCache         bool `json:"independent_cache"`
	CacheCapacity            int  `json:"cache_capacity"`
}

type singEndpoint struct {
	Address           string   `json:"address"`
	ServerName        string   `json:"serverName,omitempty"`
	Bootstrap         string   `json:"bootstrap,omitempty"`
	BootstrapStrategy string   `json:"bootstrapStrategy,omitempty"`
	QueryStrategy     string   `json:"queryStrategy,omitempty"`
	DisableCache      bool     `json:"disableCache,omitempty"`
	Timeout           int      `json:"timeoutMs,omitempty"`
	Domains           []string `json:"domains,omitempty"`
	Skip              bool     `json:"skipFallback,omitempty"`
	Final             bool     `json:"finalQuery,omitempty"`
}
type singDNSPlan struct {
	Servers       []any                   `json:"servers"`
	Hosts         map[string][]netip.Addr `json:"hosts,omitempty"`
	DisableCache  bool                    `json:"disableCache,omitempty"`
	QueryStrategy string                  `json:"queryStrategy,omitempty"`
}

func (l *localPolicy) singPlan() (string, error) {
	plan := l.plan
	plan.QueryStrategy = familyCode(l.family)
	for _, v := range plan.Servers {
		if x, ok := v.(singEndpoint); ok && x.QueryStrategy != "" && plan.QueryStrategy != "" && x.QueryStrategy != plan.QueryStrategy {
			return "", errors.New("conflicting DNS address families")
		}
	}
	b, e := json.Marshal(plan)
	return string(b), e
}
func familyCode(f string) string {
	switch f {
	case "ipv4_only":
		return "UseIPv4"
	case "ipv6_only":
		return "UseIPv6"
	}
	return ""
}
func dnsTimeout(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	d, e := time.ParseDuration(s)
	if e != nil || d < time.Millisecond || d > 10*time.Second {
		return 0, errors.New("DNS timeout must be between 1ms and 10s")
	}
	return int(d.Milliseconds()), nil
}
func (s singServer) endpoint() (singEndpoint, error) {
	var ep singEndpoint
	if s.Detour != "" && s.Detour != "direct" {
		return ep, errors.New("DNS detour requires a direct outbound")
	}
	if s.Type != "" && s.Address != "" {
		return ep, errors.New("mixed legacy and typed DNS server")
	}
	if s.Type != "hosts" && len(s.Predefined) != 0 {
		return ep, errors.New("predefined requires a hosts server")
	}
	addr := s.Server
	if s.Address != "" {
		if addr != "" || s.Port != 0 {
			return ep, errors.New("conflicting DNS endpoint fields")
		}
		addr = s.Address
	}
	if s.Type == "local" || s.Type == "hosts" {
		if addr != "" || s.Port != 0 {
			return ep, errors.New("local DNS must not have an upstream address")
		}
		if s.Type == "local" {
			addr = "localhost"
		} else {
			addr = "reject"
		}
	} else if addr == "" {
		return ep, errors.New("missing DNS address")
	}
	if s.Type != "" && s.Type != "local" && s.Type != "hosts" {
		if strings.Contains(addr, "://") {
			return ep, errors.New("typed DNS server requires a bare host")
		}
		if ip, e := netip.ParseAddr(addr); e == nil {
			addr = ip.String()
		} else if strings.ContainsAny(addr, "/:?#@[] ") {
			return ep, errors.New("invalid DNS host")
		}
		if s.Port != 0 {
			addr = net.JoinHostPort(addr, strconv.Itoa(int(s.Port)))
		} else if strings.Contains(addr, ":") && s.Type != "udp" && s.Type != "tcp" {
			addr = "[" + addr + "]"
		}
	}
	switch s.Type {
	case "":
		switch addr {
		case "local":
			addr = "localhost"
		case "rcode://refused", "rcode://name_error", "rcode://success", "rcode://server_failure":
			addr = "reject"
		}
	case "local", "hosts", "udp":
	case "tcp", "tls", "https", "quic", "h3":
		addr = s.Type + "://" + addr
	default:
		return ep, errors.New("unsupported DNS server type")
	}
	scheme, _, _ := strings.Cut(addr, "://")
	if s.Path != "" {
		if (scheme != "https" && scheme != "h3") || !strings.HasPrefix(s.Path, "/") || strings.ContainsAny(s.Path, "?#") {
			return ep, errors.New("invalid DNS path")
		}
		addr += s.Path
	}
	if s.TLS != nil {
		if (scheme != "tls" && scheme != "quic" && scheme != "https" && scheme != "h3") || !enabled(s.TLS.Enabled, true) {
			return ep, errors.New("invalid TLS setting for DNS transport")
		}
		ep.ServerName = s.TLS.Name
	}
	if strings.Contains(addr, "://") {
		u, e := url.Parse(addr)
		if e != nil || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
			return ep, errors.New("invalid DNS transport address")
		}
	}
	ep.Address = addr
	return ep, nil
}

func (d singDomains) patterns() ([]string, error) {
	var out []string
	for _, x := range []struct {
		kind string
		list []string
	}{{"full", d.Domain}, {"domain", d.Suffix}, {"keyword", d.Keyword}, {"regexp", d.Regex}} {
		for _, s := range x.list {
			if s == "" || s == "." {
				return nil, errors.New("empty DNS matcher")
			}
			if x.kind == "domain" && strings.HasPrefix(s, ".") {
				out = append(out, "regexp:"+regexp.QuoteMeta(strings.ToLower(s))+"$")
			} else {
				out = append(out, x.kind+":"+s)
			}
		}
	}
	return out, nil
}

func (d legacyDNS) compile(l *localPolicy, r legacyResolver) error {
	if d.DisableExpire || d.CacheCapacity < 0 || d.CacheCapacity > 0 && d.CacheCapacity != 1024 {
		return errors.New("unsupported DNS cache settings")
	}
	if len(d.Servers) > 128 || len(d.Rules) > 256 {
		return errors.New("too many DNS entries")
	}
	index := map[string]int{}
	eps := make([]singEndpoint, len(d.Servers))
	for i, s := range d.Servers {
		if s.Tag != "" {
			if _, ok := index[s.Tag]; ok {
				return errors.New("duplicate DNS server tag")
			}
			index[s.Tag] = i
		}
		ep, e := s.endpoint()
		if e != nil {
			return fmt.Errorf("servers[%d]: %w", i, e)
		}
		eps[i] = ep
	}
	find := func(tag string) (int, error) {
		if i, ok := index[tag]; ok {
			return i, nil
		}
		return 0, errors.New("unknown DNS server tag")
	}
	for i, s := range d.Servers {
		tag, strategy := s.AddressResolver, s.AddressStrategy
		if s.Resolver != nil {
			if tag != "" || s.Resolver.Server == "" || s.Resolver.Fallback != "" || s.Resolver.Timeout != "" || s.Resolver.DisableCache {
				return errors.New("conflicting or unsupported DNS bootstrap resolver")
			}
			tag = s.Resolver.Server
			strategy = s.Resolver.Strategy
		}
		if strategy == "" {
			strategy = s.DomainStrategy
		}
		if tag == "" {
			if strategy != "" {
				return errors.New("DNS bootstrap strategy requires resolver")
			}
			continue
		}
		n, err := find(tag)
		if err != nil {
			return err
		}
		other := d.Servers[n]
		if n == i || other.Resolver != nil || other.AddressResolver != "" || other.Type == "hosts" || eps[n].ServerName != "" || eps[n].Address == "reject" {
			return errors.New("recursive or unsupported DNS bootstrap")
		}
		var family localPolicy
		if err := family.strategy(strategy); err != nil {
			return err
		}
		eps[i].Bootstrap, eps[i].BootstrapStrategy = eps[n].Address, familyCode(family.family)
	}
	if d.Final != "" {
		if _, e := find(d.Final); e != nil {
			return fmt.Errorf("final: %w", e)
		}
	}
	if r.Server != "" && r.Server == r.Fallback || r.Server == "" && r.Fallback != "" {
		return errors.New("fallback requires a different primary DNS tag")
	}
	if r.Timeout == "" {
		r.Timeout = d.Timeout
	}
	l.plan.DisableCache = d.DisableCache || r.DisableCache
	add := func(i int, rule *singDNSRule) error {
		var ep singEndpoint
		var strategy string
		if i < 0 {
			ep.Address = "reject"
		} else {
			s := d.Servers[i]
			ep = eps[i]
			if s.Type == "hosts" {
				if len(s.Predefined) == 0 || l.plan.Hosts != nil || rule != nil || len(l.servers) > 0 {
					return errors.New("hosts must be a primary predefined resolver")
				}
				l.plan.Hosts = map[string][]netip.Addr{}
				for name, ips := range s.Predefined {
					l.plan.Hosts[name] = ips
				}
			}
			strategy = s.Strategy
		}
		timeout := r.Timeout
		if rule != nil {
			domains, err := rule.patterns()
			if err != nil {
				return err
			}
			if len(domains) == 0 {
				domains = []string{"regexp:.+"}
			}
			ep.Domains, ep.Skip, ep.Final = domains, true, true
			ep.DisableCache = rule.DisableCache
			if rule.Strategy != "" {
				strategy = rule.Strategy
			}
			if rule.Timeout != "" {
				timeout = rule.Timeout
			}
		} else if r.Strategy != "" {
			strategy = r.Strategy
		}
		var family localPolicy
		if err := family.strategy(strategy); err != nil {
			return err
		}
		ep.QueryStrategy = familyCode(family.family)
		if ep.QueryStrategy == familyCode(l.family) {
			ep.QueryStrategy = ""
		}
		ms, e := dnsTimeout(timeout)
		if e != nil {
			return e
		}
		ep.Timeout = ms
		l.servers = append(l.servers, ep.Address)
		if ep.Domains == nil && ep.ServerName == "" && ep.Bootstrap == "" && ep.QueryStrategy == "" && ms == 0 && !ep.DisableCache {
			l.plan.Servers = append(l.plan.Servers, ep.Address)
		} else {
			l.plan.Servers = append(l.plan.Servers, ep)
		}
		return nil
	}
	for i := range d.Rules {
		rule := &d.Rules[i]
		if len(rule.Outbound) > 0 && (len(rule.Outbound) != 1 || rule.Outbound[0] != "any" && rule.Outbound[0] != "direct") {
			return errors.New("unsupported DNS outbound filter")
		}
		id := -1
		switch rule.Action {
		case "", "route":
			if rule.Method != "" {
				return errors.New("method requires reject")
			}
			var err error
			id, err = find(rule.Server)
			if err != nil {
				return fmt.Errorf("rules[%d]: %w", i, err)
			}
		case "reject":
			if rule.Server != "" || rule.Method != "" && rule.Method != "default" && rule.Method != "drop" {
				return errors.New("invalid DNS reject")
			}
		default:
			return errors.New("unsupported DNS rule action")
		}
		if err := add(id, rule); err != nil {
			return err
		}
	}
	if r.Server == "" {
		r.Server = d.Final
	}
	if r.Server != "" {
		for _, tag := range []string{r.Server, r.Fallback} {
			if tag == "" {
				continue
			}
			n, e := find(tag)
			if e != nil {
				return e
			}
			if e = add(n, nil); e != nil {
				return e
			}
		}
	} else if len(eps) > 0 {
		if err := add(0, nil); err != nil {
			return err
		}
	} else if len(d.Rules) > 0 || r.Timeout != "" || l.plan.DisableCache {
		return errors.New("DNS options require a server")
	}
	return nil
}
