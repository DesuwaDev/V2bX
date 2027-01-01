package desuwa

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/DesuwaDev/Desuwa-Core/service"
)

type singAccount struct {
	Name, Username, Password, UUID, Flow string
	Auth                                 string `json:"auth_str"`
}
type singInbound struct {
	Type, Tag, Listen, Network, Method, Password string
	Port                                         uint16 `json:"listen_port"`
	FastOpen                                     bool   `json:"tcp_fast_open"`
	UDPTimeout                                   string `json:"udp_timeout"`
	Users                                        []singAccount
	Multiplex                                    *service.Multiplex
	Padding                                      []string `json:"padding_scheme"`
	Congestion                                   string   `json:"congestion_control"`
	ZeroRTT                                      bool     `json:"zero_rtt_handshake"`
	Heartbeat                                    string
	AuthTimeout                                  string `json:"auth_timeout"`
	Ignore                                       bool   `json:"ignore_client_bandwidth"`
	Up                                           int    `json:"up_mbps"`
	Down                                         int    `json:"down_mbps"`
	Obfs                                         *struct{ Type, Password string }
	TLS                                          *struct {
		Enabled bool
		Cert    string `json:"certificate_path"`
		Key     string `json:"key_path"`
		ALPN    []string
	}
	Transport *struct {
		Type, Path  string
		Host        singList[string]
		Service     string `json:"service_name"`
		Early       int    `json:"max_early_data"`
		EarlyHeader string `json:"early_data_header_name"`
	}
}

var errInbound = errors.New("unsupported standalone inbound or missing authentication")

func (in singInbound) node(p *Plan, dir string, id int) (service.Node, error) {
	n := service.Node{Protocol: in.Type, Name: in.Tag, FastOpen: in.FastOpen, UDP: true, Multiplex: in.Multiplex, Padding: in.Padding, Congestion: in.Congestion, ZeroRTT: in.ZeroRTT, Heartbeat: in.Heartbeat, AuthTimeout: in.AuthTimeout, IgnoreClient: in.Ignore, Up: in.Up, Down: in.Down}
	if n.Name == "" {
		n.Name = fmt.Sprintf("%s-%d", in.Type, id)
	}
	if in.Listen == "" {
		in.Listen = "127.0.0.1"
	}
	ip, e := netip.ParseAddr(in.Listen)
	if e != nil || in.Port == 0 || ip.Zone() != "" || ip.Is4In6() {
		return n, errInbound
	}
	n.Listen = net.JoinHostPort(ip.String(), strconv.Itoa(int(in.Port)))
	if in.Network == "tcp" {
		n.UDP = false
	} else if in.Network != "" {
		return n, errInbound
	}
	if in.UDPTimeout != "" {
		d, e := time.ParseDuration(in.UDPTimeout)
		if e != nil || d < time.Second || d%time.Second != 0 {
			return n, errInbound
		}
		n.UDPIdle = int(d / time.Second)
	}
	if in.TLS != nil {
		tls := in.TLS
		if !tls.Enabled || tls.Cert == "" || tls.Key == "" {
			return n, errInbound
		}
		resolve := func(path string) string {
			if !filepath.IsAbs(path) {
				path = filepath.Join(dir, path)
			}
			p.Paths = append(p.Paths, path)
			return path
		}
		n.TLS = &service.Certificate{Cert: resolve(tls.Cert), Key: resolve(tls.Key)}
		n.ALPN = tls.ALPN
	}
	if tr := in.Transport; tr != nil {
		if tr.Type != "ws" && (tr.Early != 0 || tr.EarlyHeader != "") || tr.Type != "grpc" && tr.Service != "" || tr.Type != "ws" && len(tr.Host) > 0 {
			return n, errInbound
		}
		switch tr.Type {
		case "ws":
			if len(tr.Host) > 1 || tr.EarlyHeader != "" && !strings.EqualFold(tr.EarlyHeader, "Sec-WebSocket-Protocol") {
				return n, errInbound
			}
			if len(tr.Host) == 1 {
				n.WSHost = tr.Host[0]
			}
			n.WSPath = tr.Path
			if n.WSPath == "" {
				n.WSPath = "/"
			}
			n.WSEarly = tr.Early
		case "http", "httpupgrade":
			if tr.Path == "" {
				tr.Path = "/"
			}
			if tr.Type == "http" {
				n.HTTPPath = tr.Path
			} else {
				n.UpgradePath = tr.Path
			}
		case "grpc":
			if tr.Service == "" || tr.Path != "" {
				return n, errInbound
			}
			n.GRPCService = tr.Service
		case "quic":
			if tr.Path != "" {
				return n, errInbound
			}
			n.QUICTransport = true
		default:
			return n, errInbound
		}
	}
	if in.Obfs != nil {
		n.Obfs = in.Obfs.Type
		n.ObfsKey = in.Obfs.Password
	}
	if in.Type == "shadowsocks" {
		n.Cipher = in.Method
		if len(in.Users) == 0 {
			in.Users = []singAccount{{Password: in.Password}}
		} else if in.Password != "" {
			if !strings.HasPrefix(n.Cipher, "2022-") {
				return n, errInbound
			}
			n.ServerKey = in.Password
			n.SSUserKeys = true
		}
	} else if in.Method != "" || in.Password != "" {
		return n, errInbound
	}
	if len(in.Users) == 0 || len(in.Users) > 65536 {
		return n, errInbound
	}
	for i, a := range in.Users {
		u := service.User{ID: i + 1}
		if in.Type != "vless" && a.Flow != "" || in.Type != "hysteria" && a.Auth != "" {
			return n, errInbound
		}
		switch in.Type {
		case "socks", "http", "mixed", "naive":
			if a.Username == "" || a.UUID != "" {
				return n, errInbound
			}
			if n.LocalAuth == nil {
				n.LocalAuth = map[int]string{}
			}
			n.LocalAuth[u.ID] = a.Username
			u.UUID = a.Password
			if in.Type == "http" || in.Type == "naive" {
				n.UDP = false
			}
		case "tuic":
			if a.Username != "" || a.Password == "" {
				return n, errInbound
			}
			if n.LocalAuth == nil {
				n.LocalAuth = map[int]string{}
			}
			n.LocalAuth[u.ID] = a.Password
			u.UUID = a.UUID
		case "vless", "vmess":
			if a.Password != "" || a.Username != "" || i > 0 && a.Flow != n.Flow {
				return n, errInbound
			}
			u.UUID = a.UUID
			n.Flow = a.Flow
		case "hysteria":
			if a.Username != "" || a.UUID != "" || a.Password != "" {
				return n, errInbound
			}
			u.UUID = a.Auth
		case "shadowsocks", "trojan", "anytls", "hysteria2":
			if a.Username != "" || a.UUID != "" {
				return n, errInbound
			}
			u.UUID = a.Password
		default:
			return n, errInbound
		}
		n.Users = append(n.Users, u)
	}
	return n, nil
}

// A standalone file is explicit: a panel OriginalPath may never open
// extra listeners independently of XBoard.
func (p *Plan) standalone(path string, data []byte) error {
	var profile singProfile
	if err := decode(data, &profile, true); err != nil {
		return err
	}
	if len(profile.Inbounds) == 0 || len(profile.Inbounds) > 128 {
		return errInbound
	}
	p.Control = profile.Experimental.Control
	profile.Experimental.Control = ControlOptions{}
	if err := p.Control.validate(); err != nil {
		return err
	}
	raw := profile.Inbounds
	profile.Inbounds = nil
	var local localPolicy
	if err := local.compileSing(p, path, profile); err != nil {
		return err
	}
	for i, entry := range raw {
		var in singInbound
		if err := decode(entry, &in, true); err != nil {
			return fmt.Errorf("inbounds[%d]: %w", i, err)
		}
		n, e := in.node(p, filepath.Dir(path), i+1)
		if e != nil {
			return fmt.Errorf("inbounds[%d]: %w", i, e)
		}
		if e = local.apply(&n); e != nil {
			return e
		}
		p.File.Nodes = append(p.File.Nodes, n)
	}
	p.remote = nil
	return p.indexProxies()
}
