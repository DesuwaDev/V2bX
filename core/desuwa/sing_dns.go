package desuwa

import (
	"encoding/json"
	"errors"
	"fmt"
)

type legacyResolver struct {
	Server, Fallback, Strategy string
}

type legacyDNS struct {
	Servers  []struct{ Tag, Address, Type, Server string }
	Strategy string
}

// Translate resolver tags to the core's ordered plan. An explicitly selected
// backup must not silently send queries to unrelated servers.
func (d legacyDNS) selectServers(r *legacyResolver) ([]string, error) {
	tags := make(map[string]string, len(d.Servers))
	var servers []string
	for _, entry := range d.Servers {
		address := entry.Address
		if address == "" {
			address = entry.Server
		}
		if entry.Type == "local" {
			address = "localhost"
		}
		if address == "" {
			return nil, errors.New("missing DNS address")
		}
		switch entry.Type {
		case "", "udp", "local":
		case "tls", "quic":
			address = entry.Type + "://" + address
		default:
			return nil, errors.New("unsupported DNS server type")
		}
		if entry.Tag != "" {
			if _, ok := tags[entry.Tag]; ok {
				return nil, errors.New("duplicate DNS server tag")
			}
			tags[entry.Tag] = address
		}
		servers = append(servers, address)
	}
	if r == nil || (r.Server == "" && r.Fallback == "") {
		return servers, nil
	}
	primary, ok := tags[r.Server]
	if !ok {
		return nil, errors.New("domain_resolver.server must reference a configured DNS tag")
	}
	if r.Fallback == "" {
		return []string{primary}, nil
	}
	backup, ok := tags[r.Fallback]
	if !ok || r.Server == r.Fallback {
		return nil, errors.New("domain_resolver.fallback must reference a different configured DNS tag")
	}
	return []string{primary, backup}, nil
}

func (l *localPolicy) singPlan() string {
	plan := map[string]any{"servers": l.servers}
	switch l.family {
	case "ipv4_only":
		plan["queryStrategy"] = "UseIPv4"
	case "ipv6_only":
		plan["queryStrategy"] = "UseIPv6"
	}
	b, _ := json.Marshal(plan)
	return string(b)
}

func (l *localPolicy) sing(data []byte) error {
	var s struct {
		DNS          legacyDNS
		Outbounds    []outbound
		Route        struct{ Rules []match }
		Experimental struct {
			Cache json.RawMessage `json:"cache_file"`
		}
		Log json.RawMessage
	}
	if e := decode(data, &s, true); e != nil {
		return e
	}
	if e := l.strategy(s.DNS.Strategy); e != nil {
		return e
	}
	if e := l.routes(s.Outbounds, s.Route.Rules); e != nil {
		return e
	}
	// Without an explicit terminal route, sing uses the first outbound.
	if l.resolver == nil && len(s.Outbounds) > 0 && s.Outbounds[0].Type == "direct" {
		l.resolver = &s.Outbounds[0].Resolver
		if err := l.strategy(l.resolver.Strategy); err != nil {
			return err
		}
	}
	var err error
	l.servers, err = s.DNS.selectServers(l.resolver)
	if err != nil {
		return fmt.Errorf("DNS: %w", err)
	}
	return nil
}
