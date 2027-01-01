package desuwa

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DesuwaDev/Desuwa-Core/service"
	"gopkg.in/yaml.v3"
)

type metaProxy struct {
	Name, Type, Server, UUID, Password, Username, Cipher, Flow, Network, SNI, ServerName string
	Port                                                                                 uint16
	TLS                                                                                  bool
	ALPN                                                                                 []string
	Skip                                                                                 bool `yaml:"skip-cert-verify"`
	UDP                                                                                  *bool
	PacketEncoding                                                                       string `yaml:"packet-encoding"`
	XUDP                                                                                 bool   `yaml:"xudp"`
	PacketAddr                                                                           bool   `yaml:"packet-addr"`
	Congestion                                                                           string `yaml:"congestion-controller"`
	Early                                                                                bool   `yaml:"reduce-rtt"`
	Auth                                                                                 string `yaml:"auth-str"`
	Up, Down, Obfs                                                                       string
	ObfsPassword                                                                         string `yaml:"obfs-password"`
	Alter                                                                                int    `yaml:"alterId"`
	Fingerprint                                                                          string `yaml:"client-fingerprint"`
	Reality                                                                              *struct {
		Key   string `yaml:"public-key"`
		Short string `yaml:"short-id"`
	} `yaml:"reality-opts"`
	WS *struct {
		Path    string
		Headers map[string]string
	} `yaml:"ws-opts"`
	GRPC *struct {
		Service string `yaml:"grpc-service-name"`
	} `yaml:"grpc-opts"`
}

type metaProfile struct {
	Control   ControlOptions        `yaml:",inline"`
	Sources   map[string]metaSource `yaml:"proxy-providers"`
	Listeners metaListeners         `yaml:",inline"`
	Mode      string
	IPv6      *bool
	Proxies   []metaProxy
	Groups    []struct {
		Type, Name, URL, Strategy string
		Use                       []string
		All                       bool       `yaml:"include-all"`
		AllNodes                  bool       `yaml:"include-all-proxies"`
		AllSources                bool       `yaml:"include-all-providers"`
		Match                     metaFilter `yaml:",inline"`
		Default                   string     `yaml:"default-selected"`
		Proxies                   []string
		Interval, Tolerance       int
		DisableUDP                bool `yaml:"disable-udp"`
	} `yaml:"proxy-groups"`
	Rules     []string
	Providers map[string]struct {
		Type, Behavior, Format, Path, URL, SHA256 string
		Interval                                  int
		Payload                                   []string
	} `yaml:"rule-providers"`
	Hosts map[string]string
	DNS   struct {
		Enable   *bool
		IPv6     *bool
		Names    []string `yaml:"nameserver"`
		Fallback []string
		Mode     string            `yaml:"enhanced-mode"`
		Fake     string            `yaml:"fake-ip-range"`
		Fake6    string            `yaml:"fake-ip-range6"`
		Filter   []string          `yaml:"fake-ip-filter"`
		Policy   map[string]string `yaml:"nameserver-policy"`
	}
}

func metaTag(name string) string {
	switch name {
	case "DIRECT":
		return "direct"
	case "REJECT", "REJECT-DROP":
		return "block"
	default:
		return name
	}
}
func (m metaProxy) outbound() (json.RawMessage, error) {
	if m.Name == "" || metaTag(m.Name) != m.Name || m.Skip {
		return nil, errors.New("invalid proxy name or insecure TLS")
	}
	ty := m.Type
	if ty == "ss" {
		ty = "shadowsocks"
	}
	if ty == "socks5" {
		ty = "socks"
	}
	raw := map[string]any{"type": ty, "tag": m.Name, "server": m.Server, "server_port": m.Port, "username": m.Username, "password": m.Password, "uuid": m.UUID, "flow": m.Flow, "alter_id": m.Alter}

	if m.PacketAddr && m.XUDP || m.PacketAddr && m.PacketEncoding != "" && m.PacketEncoding != "packetaddr" || m.XUDP && m.PacketEncoding != "" && m.PacketEncoding != "xudp" {
		return nil, errors.New("conflicting packet encodings")
	}
	if m.XUDP {
		m.PacketEncoding = "xudp"
	}
	if m.PacketAddr {
		m.PacketEncoding = "packetaddr"
	}
	if m.UDP != nil {
		if !*m.UDP && m.PacketEncoding != "" {
			return nil, errors.New("packet encoding requires UDP")
		}
		raw["udp"] = *m.UDP
	}
	if m.PacketEncoding != "" {
		raw["packet_encoding"] = m.PacketEncoding
	}
	if m.Congestion != "" || m.Early {
		if ty != "tuic" {
			return nil, errors.New("TUIC options on non-TUIC proxy")
		}
		raw["congestion_control"] = m.Congestion
		raw["zero_rtt_handshake"] = m.Early
	}
	if m.Auth != "" {
		if ty != "hysteria" || m.Password != "" {
			return nil, errors.New("auth-str requires Hysteria v1")
		}
		raw["auth_str"] = m.Auth
	}
	if m.Up != "" || m.Down != "" || m.Obfs != "" || m.ObfsPassword != "" {
		if ty != "hysteria" && ty != "hysteria2" {
			return nil, errors.New("unexpected Hysteria options")
		}
		for k, v := range map[string]string{"up_mbps": m.Up, "down_mbps": m.Down} {
			if v == "" {
				continue
			}
			n, e := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(v)), "mbps")))
			if e != nil || n < 1 || n > 1000000 {
				return nil, errors.New("invalid Hysteria bandwidth in Mbps")
			}
			raw[k] = n
		}
		if m.Obfs != "" || m.ObfsPassword != "" {
			if ty == "hysteria2" {
				raw["obfs"] = map[string]string{"type": m.Obfs, "password": m.ObfsPassword}
			} else if m.ObfsPassword == "" {
				raw["obfs"] = m.Obfs
			} else {
				return nil, errors.New("unexpected obfs-password")
			}
		}
	}
	if ty == "shadowsocks" {
		raw["method"] = m.Cipher
	} else if ty == "vmess" {
		raw["security"] = m.Cipher
	} else if m.Cipher != "" {
		return nil, errors.New("unsupported cipher option")
	}
	switch ty {
	case "trojan", "anytls", "tuic", "hysteria2", "hysteria":
		m.TLS = true
	}
	if m.ServerName != "" {
		if m.SNI != "" && m.SNI != m.ServerName {
			return nil, errors.New("conflicting TLS names")
		}
		m.SNI = m.ServerName
	}
	if !m.TLS && (m.SNI != "" || len(m.ALPN) > 0 || m.Reality != nil || m.Fingerprint != "") {
		return nil, errors.New("TLS options require TLS")
	}
	if m.TLS {
		tls := map[string]any{"enabled": true, "server_name": m.SNI, "alpn": m.ALPN}
		if m.Reality != nil {
			tls["reality"] = map[string]any{"enabled": true, "public_key": m.Reality.Key, "short_id": m.Reality.Short}
		}
		if m.Fingerprint != "" {
			tls["utls"] = map[string]any{"enabled": true, "fingerprint": m.Fingerprint}
		}
		raw["tls"] = tls
	}
	if m.Network != "ws" && m.WS != nil || m.Network != "grpc" && m.GRPC != nil {
		return nil, errors.New("conflicting transport options")
	}
	switch m.Network {
	case "", "tcp":
	case "ws":
		tr := map[string]any{"type": "ws"}
		if m.WS != nil {
			tr["path"] = m.WS.Path
			tr["headers"] = m.WS.Headers
		}
		raw["transport"] = tr
	case "grpc":
		if m.GRPC == nil {
			return nil, errors.New("missing gRPC options")
		}
		raw["transport"] = map[string]any{"type": "grpc", "service_name": m.GRPC.Service}
	default:
		return nil, errors.New("unsupported proxy transport")
	}
	return json.Marshal(raw)
}
func splitMeta(s string) ([]string, error) {
	var out []string
	level, last := 0, 0
	for i, c := range s {
		switch c {
		case '(':
			level++
		case ')':
			level--
		case ',':
			if level == 0 {
				out = append(out, strings.TrimSpace(s[last:i]))
				last = i + 1
			}
		}
		if level < 0 || level > 32 {
			return nil, errors.New("unbalanced rule")
		}
	}
	if level != 0 {
		return nil, errors.New("unbalanced rule")
	}
	return append(out, strings.TrimSpace(s[last:])), nil
}

var errMeta = errors.New("unsupported or invalid Mihomo rule")

func metaRule(s string, depth int) (singRule, error) {
	var r singRule
	if depth > 8 || len(s) > 8192 {
		return r, errMeta
	}
	parts, e := splitMeta(s)
	if e != nil || len(parts) < 2 {
		return r, errMeta
	}
	key := strings.ToUpper(parts[0])
	if depth == 0 {
		if len(parts) == 4 && parts[3] == "no-resolve" {
			return r, errors.New("no-resolve requires a non-resolving route")
		}
		r.Outbound = metaTag(parts[len(parts)-1])
		if strings.HasPrefix(r.Outbound, "_desuwa_source_") {
			return r, errMeta
		}
		parts = parts[:len(parts)-1]
		if key == "MATCH" && len(parts) == 1 && r.Outbound != "" {
			return r, nil
		}
	}
	if len(parts) != 2 || parts[1] == "" {
		return r, errMeta
	}
	val := parts[1]
	switch key {
	case "AND", "OR", "NOT":
		if !strings.HasPrefix(val, "(") || !strings.HasSuffix(val, ")") {
			return r, errMeta
		}
		nested, e := splitMeta(val[1 : len(val)-1])
		if e != nil || len(nested) > 256 {
			return r, errMeta
		}
		r.Type = "logical"
		r.Mode = strings.ToLower(key)
		if key == "NOT" {
			if len(nested) != 1 {
				return r, errMeta
			}
			r.Mode = "and"
			r.Invert = true
		}
		for _, v := range nested {
			if !strings.HasPrefix(v, "(") || !strings.HasSuffix(v, ")") {
				return r, errMeta
			}
			sub, e := metaRule(v[1:len(v)-1], depth+1)
			if e != nil {
				return r, e
			}
			r.Rules = append(r.Rules, sub)
		}
	case "DOMAIN":
		r.Domain = []string{val}
	case "DOMAIN-SUFFIX":
		r.Suffix = []string{val}
	case "DOMAIN-KEYWORD":
		r.Keyword = []string{val}
	case "DOMAIN-REGEX":
		r.Regex = []string{val}
	case "IP-CIDR", "IP-CIDR6":
		r.IP = []string{val}
	case "SRC-IP-CIDR":
		r.SourceIP = []string{val}
	case "GEOSITE":
		r.GeoSite = []string{val}
	case "GEOIP":
		r.GeoIP = []string{val}
	case "NETWORK":
		r.Network = []string{strings.ToLower(val)}
	case "RULE-SET":
		r.Sets = []string{val}
	case "DST-PORT", "SRC-PORT":
		for _, port := range strings.Split(val, "/") {
			if strings.Contains(port, "-") {
				span := strings.Replace(port, "-", ":", 1)
				if key == "SRC-PORT" {
					r.SourceRange = append(r.SourceRange, span)
				} else {
					r.Range = append(r.Range, span)
				}
			} else {
				n, e := strconv.ParseUint(port, 10, 16)
				if e != nil || n == 0 {
					return r, errMeta
				}
				if key == "SRC-PORT" {
					r.SourcePort = append(r.SourcePort, uint16(n))
				} else {
					r.Port = append(r.Port, uint16(n))
				}
			}
		}
	default:
		return r, errMeta
	}
	return r, nil
}
func strictYAML(data []byte, out any) error {
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("unsupported, duplicate or malformed Mihomo YAML fields")
	}
	return nil
}
func (l *localPolicy) mihomo(p *Plan, path string, data []byte) error {
	var m metaProfile
	if e := strictYAML(data, &m); e != nil {
		return e
	}
	if m.Control != (ControlOptions{}) {
		return errors.New("controller requires standalone mode")
	}
	a := m.Listeners
	if a.MixedPort != 0 || a.HTTPPort != 0 || a.SOCKSPort != 0 || a.Bind != "" || a.LAN || len(a.Authentication) != 0 {
		return errors.New("use a standalone .yaml file for local gateways")
	}
	return l.applyMeta(p, path, m)
}
func (l *localPolicy) applyMeta(p *Plan, path string, m metaProfile) error {
	if m.Mode != "" && m.Mode != "rule" {
		return errors.New("Mihomo node policy requires rule mode")
	}
	if err := m.expandSources(p, path); err != nil {
		return err
	}
	s := singProfile{Route: singRoute{Final: "direct"}}
	for i, proxy := range m.Proxies {
		raw, e := proxy.outbound()
		if e != nil {
			return fmt.Errorf("proxies[%d]: %w", i, e)
		}
		s.Outbounds = append(s.Outbounds, raw)
	}
	for _, g := range m.Groups {
		if g.Name == "" || g.Name != metaTag(g.Name) || g.Interval < 0 || g.Interval > 86400 {
			return errMeta
		}
		group := service.Group{DisableUDP: g.DisableUDP, Tag: g.Name, URL: g.URL, Strategy: g.Strategy, Default: metaTag(g.Default), Tolerance: g.Tolerance, Type: g.Type}
		if group.Type == "select" {
			group.Type = "selector"
		}
		if group.Type == "url-test" {
			group.Type = "urltest"
		}
		if g.Interval > 0 {
			group.Interval = (time.Duration(g.Interval) * time.Second).String()
		}
		for _, name := range g.Proxies {
			group.Outbounds = append(group.Outbounds, metaTag(name))
		}
		raw, e := json.Marshal(group)
		if e != nil {
			return e
		}
		s.Outbounds = append(s.Outbounds, raw)
	}
	mrsBudget := 8 << 20
	if len(m.Providers) > 64 {
		return errMeta
	}
	for tag, provider := range m.Providers {
		if provider.Type != "http" && provider.SHA256 != "" || provider.Type == "inline" && provider.Format == "mrs" {
			return errMeta
		}
		var payload = provider.Payload
		if provider.Type != "inline" {
			var blob []byte
			var e error
			if len(payload) != 0 {
				return errMeta
			}
			switch provider.Type {
			case "file":
				if provider.URL != "" || provider.Path == "" {
					return errMeta
				}
				file := provider.Path
				if !filepath.IsAbs(file) {
					file = filepath.Join(filepath.Dir(path), file)
				}
				blob, e = p.read(file)
			case "http":
				if provider.Interval < 0 || provider.Interval > 2592000 {
					return errMeta
				}
				set := singSet{URL: provider.URL, Hash: provider.SHA256}
				if provider.Interval > 0 {
					set.Interval = (time.Duration(provider.Interval) * time.Second).String()
				}
				blob, _, e = p.remoteSet(set)
			default:
				return errMeta
			}
			if e != nil {
				return e
			}
			switch provider.Format {
			case "mrs":
				rule, err := l.decodeMRS(blob, provider.Behavior, &mrsBudget)
				if err != nil {
					return err
				}
				s.Route.Sets = append(s.Route.Sets, singSet{Tag: tag, Type: "inline", Rules: []singRule{rule}})
				continue
			case "", "yaml":
				var doc struct{ Payload []string }
				if e = strictYAML(blob, &doc); e != nil {
					return e
				}
				payload = doc.Payload
			case "text":
				for _, line := range strings.Split(string(blob), "\n") {
					v := strings.TrimSpace(line)
					if v != "" && !strings.HasPrefix(v, "#") {
						payload = append(payload, v)
					}
				}
			default:
				return errMeta
			}
		}
		if len(payload) == 0 || len(payload) > 4096 {
			return errMeta
		}
		set := singSet{Tag: tag, Type: "inline"}
		var r singRule
		for _, v := range payload {
			if v == "" {
				return errMeta
			}
			switch provider.Behavior {
			case "domain":
				if strings.HasPrefix(v, "+.") {
					r.Suffix = append(r.Suffix, v[2:])
				} else if strings.Contains(v, "*") {
					return errMeta
				} else if strings.HasPrefix(v, ".") {
					r.Suffix = append(r.Suffix, v)
				} else {
					r.Domain = append(r.Domain, v)
				}
			case "ipcidr":
				r.IP = append(r.IP, v)
			case "classical":
				rule, e := metaRule(v, 1)
				if e != nil {
					return e
				}
				set.Rules = append(set.Rules, rule)
			default:
				return errMeta
			}
		}
		if provider.Behavior != "classical" {
			set.Rules = []singRule{r}
		}
		s.Route.Sets = append(s.Route.Sets, set)
	}
	for i, line := range m.Rules {
		r, e := metaRule(line, 0)
		if e != nil {
			return fmt.Errorf("rules[%d]: %w", i, e)
		}
		s.Route.Rules = append(s.Route.Rules, r)
	}
	dns := m.DNS
	if dns.Enable != nil && !*dns.Enable && (dns.Mode != "" || len(dns.Names)+len(dns.Policy)+len(dns.Fallback) > 0) {
		return errors.New("disabled DNS with active settings")
	}
	if m.IPv6 != nil && !*m.IPv6 || dns.IPv6 != nil && !*dns.IPv6 {
		s.DNS.Strategy = "ipv4_only"
	}
	if dns.Mode != "" && dns.Mode != "redir-host" && dns.Mode != "fake-ip" {
		return errMeta
	}
	if dns.Mode == "fake-ip" {
		if dns.Fake == "" {
			dns.Fake = "198.18.0.0/16"
		}
		l.capture = &service.DNSCapture{TCP: true, UDP: true, IPv4: dns.Fake, IPv6: dns.Fake6, Exclude: dns.Filter}
	} else if dns.Fake != "" || dns.Fake6 != "" || len(dns.Filter) > 0 {
		return errMeta
	}
	if len(dns.Policy) > 0 || len(dns.Fallback) > 0 || len(dns.Names) > 0 || len(m.Hosts) > 0 {
		names := dns.Names
		if len(names) == 0 {
			names = []string{"local"}
		}
		for i, addr := range append(append([]string{}, names...), dns.Fallback...) {
			s.DNS.Servers = append(s.DNS.Servers, singServer{Tag: fmt.Sprintf("dns%d", i), Address: strings.TrimPrefix(addr, "udp://")})
		}
		// Longer suffixes precede broader matches. Never rely on map iteration order.
		keys := make([]string, 0, len(dns.Policy))
		for k := range dns.Policy {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if len(keys[i]) == len(keys[j]) {
				return keys[i] < keys[j]
			}
			return len(keys[i]) > len(keys[j])
		})
		for i, key := range keys {
			tag := fmt.Sprintf("rule%d", i)
			r := singDNSRule{Server: tag}
			if strings.HasPrefix(key, "+.") {
				r.Suffix = []string{key[2:]}
			} else if strings.ContainsAny(key, "*,:") {
				return errMeta
			} else {
				r.Domain = []string{key}
			}
			s.DNS.Servers = append(s.DNS.Servers, singServer{Tag: tag, Address: strings.TrimPrefix(dns.Policy[key], "udp://")})
			s.DNS.Rules = append(s.DNS.Rules, r)
		}
		if e := l.compileSing(p, path, s); e != nil {
			return e
		}
		for i := 1; i < len(names)+len(dns.Fallback); i++ {
			ep, e := s.DNS.Servers[i].endpoint()
			if e != nil {
				return e
			}
			l.plan.Servers = append(l.plan.Servers, ep)
		}
		if len(m.Hosts) > 0 {
			l.plan.Hosts = map[string][]netip.Addr{}
			for name, addr := range m.Hosts {
				ip, e := netip.ParseAddr(addr)
				if e != nil {
					return errMeta
				}
				l.plan.Hosts[name] = []netip.Addr{ip}
			}
		}
		return nil
	}
	return l.compileSing(p, path, s)
}

type metaListeners struct {
	MixedPort      uint16   `yaml:"mixed-port"`
	HTTPPort       uint16   `yaml:"port"`
	SOCKSPort      uint16   `yaml:"socks-port"`
	Bind           string   `yaml:"bind-address"`
	LAN            bool     `yaml:"allow-lan"`
	Authentication []string `yaml:"authentication"`
}

func (p *Plan) standaloneMeta(path string, data []byte) error {
	var m metaProfile
	if e := strictYAML(data, &m); e != nil {
		return e
	}
	p.Control = m.Control
	if err := p.Control.validate(); err != nil {
		return err
	}
	listen := m.Listeners
	if listen.LAN || len(listen.Authentication) == 0 || len(listen.Authentication) > 65536 {
		return errInbound
	}
	if listen.Bind == "" || listen.Bind == "*" {
		listen.Bind = "127.0.0.1"
	}
	ip, e := netip.ParseAddr(listen.Bind)
	if e != nil || !ip.IsLoopback() {
		return errInbound
	}
	var users []singAccount
	for _, item := range listen.Authentication {
		name, key, ok := strings.Cut(item, ":")
		if !ok || name == "" || key == "" {
			return errInbound
		}
		users = append(users, singAccount{Username: name, Password: key})
	}
	var local localPolicy
	if e := local.applyMeta(p, path, m); e != nil {
		return e
	}
	ports := map[uint16]bool{}
	for _, in := range []singInbound{{Type: "mixed", Port: listen.MixedPort}, {Type: "socks", Port: listen.SOCKSPort}, {Type: "http", Port: listen.HTTPPort}} {
		if in.Port == 0 {
			continue
		}
		if ports[in.Port] {
			return errors.New("duplicate listener port")
		}
		ports[in.Port] = true
		in.Listen = listen.Bind
		in.Users = users
		n, e := in.node(p, filepath.Dir(path), len(p.File.Nodes)+1)
		if e != nil {
			return e
		}
		if e = local.apply(&n); e != nil {
			return e
		}
		p.File.Nodes = append(p.File.Nodes, n)
	}
	if len(p.File.Nodes) == 0 {
		return errInbound
	}
	p.remote = nil
	return p.indexProxies()
}
