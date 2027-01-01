package desuwa

import (
	"bytes"
	"errors"
	"net/netip"
	"path/filepath"
	"strings"
	"time"

	"github.com/DesuwaDev/Desuwa-Core/service"
	"gopkg.in/yaml.v3"
)

func (p *Plan) hy2(n *service.Node, path string) error {
	var h struct {
		QUIC struct {
			Stream    uint64        `yaml:"initStreamReceiveWindow"`
			StreamMax uint64        `yaml:"maxStreamReceiveWindow"`
			Conn      uint64        `yaml:"initConnReceiveWindow"`
			ConnMax   uint64        `yaml:"maxConnReceiveWindow"`
			Idle      time.Duration `yaml:"maxIdleTimeout"`
			Streams   int           `yaml:"maxIncomingStreams"`
			Disable   bool          `yaml:"disablePathMTUDiscovery"`
		} `yaml:"quic"`
		Ignore     bool          `yaml:"ignoreClientBandwidth"`
		Disable    bool          `yaml:"disableUDP"`
		Idle       time.Duration `yaml:"udpIdleTimeout"`
		Resolver   struct{ Type string }
		Masquerade struct{ Type string }
		ACL        struct{ Inline []string }
	}
	b, e := p.read(path)
	if e != nil {
		return e
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if dec.Decode(&h) != nil {
		return errors.New("unsupported Hysteria2 YAML field or value")
	}
	if h.Resolver.Type != "" && h.Resolver.Type != "system" || h.Masquerade.Type != "" && h.Masquerade.Type != "404" {
		return errors.New("unsupported Hysteria2 resolver or masquerade")
	}
	q := h.QUIC
	if q.Stream > 1<<30 || q.Conn > 1<<30 || q.StreamMax > 1<<30 || q.ConnMax > 1<<30 || q.StreamMax > 0 && q.StreamMax < q.Stream || q.ConnMax > 0 && q.ConnMax < q.Conn || q.Streams < 0 || q.Streams > 1<<20 || q.Idle < 0 || q.Idle > time.Hour || h.Idle < 0 || h.Idle > time.Hour {
		return errors.New("invalid Hysteria2 limits")
	}
	n.QUICWindow = &service.QUICWindow{Stream: q.Stream, StreamMax: q.StreamMax, Conn: q.Conn, ConnMax: q.ConnMax, Idle: int(q.Idle / time.Second), Streams: q.Streams, DisablePMTU: q.Disable}
	if h.Disable {
		n.UDP = false
	}
	if h.Idle > 0 {
		n.UDPIdle = int(h.Idle / time.Second)
	}
	if h.Ignore {
		n.IgnoreClient = true
	}
	type rule struct {
		deny  bool
		match func(string, netip.Addr) bool
	}
	var list []rule
	for _, raw := range h.ACL.Inline {
		action, arg, ok := strings.Cut(strings.TrimSpace(raw), "(")
		if !ok || !strings.HasSuffix(arg, ")") || action != "direct" && action != "reject" {
			return errors.New("unsupported Hysteria2 ACL action")
		}
		matcher, e := p.matcher(filepath.Dir(path), strings.TrimSpace(strings.TrimSuffix(arg, ")")))
		if e != nil {
			return e
		}
		list = append(list, rule{action == "reject", matcher})
	}
	if len(list) > 0 {
		n.LocalDeny = func(name string, ip netip.Addr) bool {
			for _, r := range list {
				if r.match(name, ip) {
					return r.deny
				}
			}
			return false
		}
	}
	return nil
}
