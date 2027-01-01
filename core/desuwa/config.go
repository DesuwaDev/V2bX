// Package desuwa translates V2bX profiles into one in-process Desuwa service.
// Profiles select configuration defaults, never a second proxy process.
package desuwa

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/DesuwaDev/Desuwa-Core/service"
	"github.com/InazumaV/V2bX/api/panel"
	"github.com/InazumaV/V2bX/common/json5"
	"github.com/InazumaV/V2bX/conf"
)

type profile struct {
	Type, Name, OriginalPath, DnsConfigPath, RouteConfigPath, OutboundConfigPath, InboundConfigPath, AssetPath string
	Default                                                                                                    *service.Node `json:"DesuwaOptions"`
	NTP                                                                                                        conf.SingNtpConfig
	Log                                                                                                        json.RawMessage
	XrayConnectionConfig                                                                                       *conf.XrayConnectionConfig
}
type document struct {
	Log       conf.LogConfig
	Cores     []profile
	Nodes     []json.RawMessage
	RouteSets json.RawMessage `json:"route_sets"`
	Memory    int             `json:"memory_mb"`
	Drain     int             `json:"drain_seconds"`
	Sessions  int             `json:"max_total_sessions"`
	Streams   int             `json:"max_total_streams"`
	UDP       int             `json:"max_total_udp_streams"`
}
type options struct {
	conf.ApiConfig
	Core, CoreName, Name, ListenIP, SendIP, ApiKeyEnv                                                 string
	ListenPort, ServerPort, Port                                                                      int
	AllowPlain, RequireReality                                                                        bool
	UDP, Audit, Chains, Routing, ChainUDP, Upgrade                                                    *bool
	StateDir                                                                                          string
	AuditPersist                                                                                      bool
	CheckpointSeconds                                                                                 int
	EnableProxyProtocol, EnableFallback, EnableTFO, TCPFastOpen, EnableUot, EnableDNS, DisableIVCheck bool
	EnableSniff, SniffEnabled, SniffOverrideDestination, DisableSniffing                              *bool
	DNSType, DomainStrategy, Hysteria2ConfigPath, OutboundFamily                                      string
	ReportMinTraffic, MinReportTraffic, DeviceOnlineMinTraffic                                        int64
	LimitConfig                                                                                       conf.LimitConfig
	CertConfig                                                                                        conf.CertConfig
	MultiplexConfig                                                                                   *conf.MultiplexConfig
	FallBackConfigs                                                                                   json.RawMessage
	DesuwaOptions                                                                                     json.RawMessage
}
type Plan struct {
	Control      ControlOptions `json:"-"`
	proxies      map[string]proxyView
	display      map[string]string
	remoteClient *http.Client
	Refresh      time.Duration
	remote       map[string][]byte
	deadline     time.Time
	received     int
	geo          map[string]matcher
	File         service.File
	Log          conf.LogConfig
	Paths        []string
	certs        []conf.CertConfig
}

func (p *Plan) read(path string) ([]byte, error) {
	if path == "" {
		return nil, errors.New("empty file path")
	}
	path = filepath.Clean(path)
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (8<<20)+1))
	if err != nil || len(b) > 8<<20 {
		return nil, errors.New("unreadable or oversized configuration")
	}
	p.Paths = append(p.Paths, path)
	return b, nil
}
func decode(b []byte, out any, strict bool) error {
	raw, err := io.ReadAll(json5.NewTrimNodeReader(bytes.NewReader(b)))
	if err != nil || !json.Valid(raw) {
		return errors.New("invalid configuration JSON")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if strict {
		d.DisallowUnknownFields()
	}
	if err = d.Decode(out); err != nil {
		var field *json.UnmarshalTypeError
		if errors.As(err, &field) {
			return fmt.Errorf("invalid type for %s", field.Field)
		}
		if strings.HasPrefix(err.Error(), "json: unknown field") {
			return err
		}
		return errors.New("invalid configuration value")
	}
	return nil
}
func enabled(v *bool, def bool) bool {
	if v != nil {
		return *v
	}
	return def
}
func kind(s string) string {
	switch v := strings.ToLower(strings.TrimSpace(s)); v {
	case "clash", "clash.meta":
		return "mihomo"
	case "sb", "sing-box", "singbox":
		return "sing"
	case "hy2", "hysteria-2":
		return "hysteria2"
	case "desuwa-core", "desuwacore":
		return "desuwa"
	case "v2ray":
		return "vmess"
	case "ss":
		return "shadowsocks"
	case "socks5":
		return "socks"
	case "hy", "hysteria1":
		return "hysteria"
	case "tuic5":
		return "tuic"
	default:
		return v
	}
}
func Load(path string) (*Plan, error) {
	p := &Plan{}
	data, e := p.read(path)
	if e != nil {
		return nil, e
	}
	if ext := strings.ToLower(filepath.Ext(path)); ext == ".yaml" || ext == ".yml" {
		if e = p.standaloneMeta(path, data); e != nil {
			return nil, e
		}
		return p, nil
	}
	var doc document
	if e = decode(data, &doc, true); e != nil {
		var probe struct{ Inbounds json.RawMessage }
		if decode(data, &probe, false) == nil && len(probe.Inbounds) > 0 {
			if err := p.standalone(path, data); err != nil {
				return nil, err
			}
			return p, nil
		}
		return nil, e
	}
	p.Log = doc.Log
	if len(doc.Nodes) == 0 {
		return nil, errors.New("Nodes is empty")
	}
	p.File = service.File{MemoryMB: doc.Memory, Drain: doc.Drain, MaxTotalSessions: doc.Sessions, MaxTotalStreams: doc.Streams, MaxTotalUDP: doc.UDP, RouteSets: doc.RouteSets}
	profiles := map[string]*profile{}
	for i := range doc.Cores {
		c := &doc.Cores[i]
		c.Type = kind(c.Type)
		switch c.Type {
		case "sing", "mihomo", "xray", "hysteria2", "desuwa":
		default:
			return nil, fmt.Errorf("Cores[%d]: unknown type", i)
		}
		if c.Name == "" {
			c.Name = c.Type
		}
		if profiles[c.Name] != nil {
			return nil, fmt.Errorf("Cores[%d]: duplicate name", i)
		}
		profiles[c.Name] = c
	}
	for i, b := range doc.Nodes {
		n, err := p.node(b, profiles, doc.Cores)
		if err != nil {
			return nil, fmt.Errorf("Nodes[%d]: %w", i, err)
		}
		p.File.Nodes = append(p.File.Nodes, n)
	}
	p.remote = nil
	return p, nil
}
func (p *Plan) node(b []byte, named map[string]*profile, cores []profile) (service.Node, error) {
	var n service.Node
	var groups struct {
		Include                                      string
		ApiConfig, Options, XrayOptions, SingOptions json.RawMessage
		Protocol                                     string
	}
	if e := decode(b, &groups, false); e != nil {
		return n, e
	}
	if groups.Include != "" {
		if strings.Contains(groups.Include, "://") {
			return n, errors.New("Include requires a local file")
		}
		file := groups.Include
		if !filepath.IsAbs(file) && len(p.Paths) > 0 {
			if _, err := os.Stat(file); os.IsNotExist(err) {
				file = filepath.Join(filepath.Dir(p.Paths[0]), file)
			}
		}
		inc, e := p.read(file)
		if e != nil {
			return n, e
		}
		groups = struct {
			Include                                      string
			ApiConfig, Options, XrayOptions, SingOptions json.RawMessage
			Protocol                                     string
		}{}
		if e = decode(inc, &groups, false); e != nil {
			return n, e
		}
		if groups.Include != "" {
			return n, errors.New("recursive Include")
		}
		b = inc
	}
	if groups.Protocol != "" {
		if err := decode(b, &n, true); err != nil {
			return n, err
		}
		if n.Panel != nil {
			n.Panel.Link = &service.Link{Events: panel.Notifications{}}
		}
		return n, nil
	}
	var opt options
	opt.Timeout = 30
	opt.APIHost = "http://127.0.0.1"
	var flat map[string]json.RawMessage
	if e := decode(b, &flat, false); e != nil {
		return n, e
	}
	for k := range flat {
		switch strings.ToLower(k) {
		case "options", "apiconfig", "include", "xrayoptions", "singoptions":
			delete(flat, k)
		}
	}
	wire, _ := json.Marshal(flat)
	if err := decode(wire, &opt, true); err != nil {
		return n, err
	}
	if groups.ApiConfig != nil {
		if e := decode(groups.ApiConfig, &opt, true); e != nil {
			return n, e
		}
	}
	if groups.Options != nil {
		var inner map[string]json.RawMessage
		if e := decode(groups.Options, &inner, false); e != nil {
			return n, e
		}
		for k, x := range inner {
			switch strings.ToLower(k) {
			case "singoptions":
				groups.SingOptions = x
				delete(inner, k)
			case "xrayoptions":
				groups.XrayOptions = x
				delete(inner, k)
			}
		}
		x, _ := json.Marshal(inner)
		if e := decode(x, &opt, true); e != nil {
			return n, e
		}
	}
	for _, x := range []json.RawMessage{groups.XrayOptions, groups.SingOptions} {
		if x != nil {
			if e := decode(x, &opt, true); e != nil {
				return n, e
			}
		}
	}
	opt.Core = kind(opt.Core)
	var profile *profile
	if opt.CoreName != "" {
		profile = named[opt.CoreName]
		if profile == nil {
			return n, errors.New("unknown CoreName")
		}
	}
	if profile == nil {
		for i := range cores {
			c := &cores[i]
			if opt.Core != "" && c.Type != opt.Core {
				continue
			}
			if opt.Core == "" && len(cores) > 1 {
				proto := kind(opt.NodeType)
				if c.Type == "hysteria2" && proto != "hysteria2" {
					continue
				}
				if c.Type == "xray" && proto != "vless" && proto != "vmess" && proto != "trojan" && proto != "shadowsocks" {
					continue
				}
			}
			if profile == nil || c.Name > profile.Name {
				profile = c
			}
		}
		if profile == nil && len(cores) == 1 && (cores[0].Type == "desuwa" || opt.Core == "desuwa") {
			profile = &cores[0]
		}
	}
	switch opt.Core {
	case "", "sing", "mihomo", "xray", "hysteria2", "desuwa":
	default:
		return n, errors.New("unknown Core")
	}
	if profile == nil && len(cores) > 0 {
		return n, errors.New("no matching core profile")
	}
	if profile != nil && profile.Default != nil {
		x, _ := json.Marshal(profile.Default)
		if err := json.Unmarshal(x, &n); err != nil {
			return n, err
		}
	}
	if opt.DesuwaOptions != nil {
		if e := decode(opt.DesuwaOptions, &n, true); e != nil {
			return n, e
		}
	}
	if n.Panel != nil || n.Users != nil {
		return n, errors.New("DesuwaOptions cannot override identity")
	}
	if opt.NodeID < 1 || opt.APIHost == "" || (opt.Key == "") == (opt.ApiKeyEnv == "") {
		return n, errors.New("set ApiHost, NodeID and exactly one of ApiKey, ApiKeyEnv")
	}
	n.Protocol = kind(opt.NodeType)
	n.Name = opt.Name
	if n.Name == "" {
		n.Name = fmt.Sprintf("%s-%d", n.Protocol, opt.NodeID)
	}
	if opt.ListenIP == "" {
		opt.ListenIP = "0.0.0.0"
	}
	if n.Listen != "" {
		return n, errors.New("use ListenPort or panel server_port")
	}
	n.ListenIP = opt.ListenIP
	if _, e := netip.ParseAddr(n.ListenIP); e != nil {
		return n, errors.New("invalid ListenIP")
	}
	if opt.SendIP != "" {
		n.SendIP = opt.SendIP
	}
	n.FastOpen = opt.EnableTFO || opt.TCPFastOpen || n.FastOpen
	n.UDP = enabled(opt.UDP, n.Protocol != "http" && n.Protocol != "naive")
	if opt.SniffOverrideDestination != nil && *opt.SniffOverrideDestination {
		return n, errors.New("destination override requires an explicit routing rule")
	}
	if len(opt.FallBackConfigs) > 0 {
		switch string(opt.FallBackConfigs) {
		case "null", "{}", "[]":
		default:
			return n, errors.New("fallback targets are not supported")
		}
	}
	n.ExplicitPlain = opt.AllowPlain || (n.Protocol == "vless" || n.Protocol == "http" || n.Protocol == "socks") && opt.CertConfig.CertMode == "none"
	port := 0
	for _, v := range []int{opt.ListenPort, opt.ServerPort, opt.Port} {
		if v != 0 {
			if v < 1 || v > 65535 || port != 0 && port != v {
				return n, errors.New("invalid or conflicting local ports")
			}
			port = v
		}
	}
	if opt.ReportMinTraffic == 0 {
		opt.ReportMinTraffic = opt.MinReportTraffic
	}
	if min(opt.ReportMinTraffic, opt.DeviceOnlineMinTraffic) < 0 || max(opt.ReportMinTraffic, opt.DeviceOnlineMinTraffic) > 1<<40 {
		return n, errors.New("invalid traffic threshold")
	}
	limits := opt.LimitConfig
	if min(limits.SpeedLimit, limits.IPLimit, limits.ConnLimit) < 0 || max(limits.SpeedLimit, limits.IPLimit, limits.ConnLimit) > 1000000 {
		return n, errors.New("invalid limit")
	}
	if limits.EnableIpRecorder || opt.EnableFallback || opt.DisableIVCheck {
		return n, errors.New("unsupported IP recorder, fallback or disabled IV check")
	}
	if opt.EnableProxyProtocol && len(n.ProxyFrom) == 0 {
		n.ProxyFrom = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	}
	if opt.MultiplexConfig != nil {
		m := opt.MultiplexConfig
		n.Multiplex = &service.Multiplex{Enabled: m.Enabled, Padding: m.Padding}
		if m.Brutal.Enabled {
			wire, _ := json.Marshal(map[string]any{"brutal": map[string]any{"enabled": true, "up_mbps": m.Brutal.UpMbps, "down_mbps": m.Brutal.DownMbps}})
			if e := json.Unmarshal(wire, n.Multiplex); e != nil {
				return n, e
			}
		}
	}
	if e := p.certificate(&n, opt.CertConfig); e != nil {
		return n, e
	}
	if opt.RequireReality || n.Protocol == "trojan" && n.TLS == nil {
		if n.TLS != nil || opt.AllowPlain || n.Protocol != "vless" && n.Protocol != "trojan" {
			return n, errors.New("RequireReality needs VLESS or Trojan without a local certificate")
		}
		if n.Reality == nil {
			n.Reality = &service.Reality{}
		}
	}
	upgrade := enabled(opt.Upgrade, true)
	link := &service.Link{Key: opt.Key, Timeout: opt.Timeout, Port: port, Source: opt.APISendIP, Events: panel.Notifications{Upgrade: upgrade}, Upgrade: upgrade, AutoSecurity: true,
		Speed: limits.SpeedLimit, Devices: limits.IPLimit, Streams: limits.ConnLimit, ReportBytes: opt.ReportMinTraffic * 1024, OnlineBytes: opt.DeviceOnlineMinTraffic * 1000}
	if limits.EnableDynamicSpeedLimit {
		d := limits.DynamicSpeedLimitConfig
		if d == nil || d.Traffic < 1 || d.SpeedLimit < 1 || d.SpeedLimit > 1000000 || d.Periodic < 1 || d.Periodic > 86400 || d.ExpireTime < 1 || d.ExpireTime > 525600 {
			return n, errors.New("invalid DynamicSpeedLimitConfig")
		}
		link.DynamicPeriod = d.Periodic
		link.DynamicBytes = d.Traffic
		link.DynamicSpeed = d.SpeedLimit
		link.DynamicMinutes = d.ExpireTime
	}
	n.Panel = &service.Panel{Link: link, URL: strings.TrimSuffix(opt.APIHost, "/"), ID: opt.NodeID, Token: opt.ApiKeyEnv, Routing: enabled(opt.Routing, true), Audit: enabled(opt.Audit, true), AuditPersist: opt.AuditPersist, StateDir: opt.StateDir, Checkpoint: opt.CheckpointSeconds, Chains: enabled(opt.Chains, true), ChainUDP: enabled(opt.ChainUDP, false)}
	if err := p.policy(&n, profile, opt); err != nil {
		return n, err
	}
	return n, nil
}
