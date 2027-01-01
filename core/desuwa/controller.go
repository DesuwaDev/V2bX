package desuwa

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/DesuwaDev/Desuwa-Core/service"
	"golang.org/x/net/netutil"
)

type ControlOptions struct {
	Listen string `yaml:"external-controller" json:"external_controller"`
	Secret string `yaml:"secret" json:"secret"`
}

var errControl = errors.New("controller needs a numeric loopback IP, port and 16-256 printable non-space ASCII secret")

func (o ControlOptions) validate() error {
	if o == (ControlOptions{}) {
		return nil
	}
	a, e := netip.ParseAddrPort(o.Listen)
	if e != nil || a.Port() == 0 || a.Addr().Zone() != "" || !a.Addr().IsLoopback() || len(o.Secret) < 16 || len(o.Secret) > 256 {
		return errControl
	}
	for _, b := range o.Secret {
		if b < 33 || b > 126 {
			return errControl
		}
	}
	return nil
}

// Serialize only display names, types and configured membership. A raw
// outbound can contain credentials, TLS material and provider addresses.
type proxyView struct {
	Name string   `json:"name"`
	Type string   `json:"type"`
	All  []string `json:"all,omitempty"`
	Now  string   `json:"now,omitempty"`
}

func (p *Plan) name(tag string) string {
	if tag == "direct" {
		return "DIRECT"
	}
	if tag == "block" {
		return "REJECT"
	}
	if v := p.display[tag]; v != "" {
		return v
	}
	return tag
}

var errSelection = errors.New("unavailable or ambiguous controller selection")

func (p *Plan) indexProxies() error {
	if p.Control.Listen == "" {
		return nil
	}
	var doc struct {
		Out []service.Group `json:"custom_outbounds"`
	}
	if b := p.File.Nodes[0].LocalPolicy; len(b) > 0 && json.Unmarshal(b, &doc) != nil {
		return errSelection
	}
	m := map[string]proxyView{"DIRECT": {Name: "DIRECT", Type: "Direct"}, "REJECT": {Name: "REJECT", Type: "Reject"}}
	for _, g := range doc.Out {
		name := p.name(g.Tag)
		if _, ok := m[name]; ok || len(name) > 768 || strings.ContainsAny(name, "\r\n\x00") {
			return errSelection
		}
		v := proxyView{Name: name, Type: g.Type}
		for _, key := range g.Outbounds {
			v.All = append(v.All, p.name(key))
		}
		switch g.Type {
		case "selector":
			if len(v.All) == 0 {
				return errSelection
			}
			v.Type = "Selector"
			v.Now = p.name(g.Default)
			if g.Default == "" {
				v.Now = v.All[0]
			}
		case "urltest":
			v.Type = "URLTest"
		case "fallback":
			v.Type = "Fallback"
		case "load-balance":
			v.Type = "LoadBalance"
		}
		m[name] = v
	}
	p.proxies = m
	return nil
}

// Clone the local policy once. Standalone listeners share it. Keep the
// precompiled route sets and DNS plans and never refetch a subscription
// in response to a controller request.
func (p *Plan) selectMember(group, name string) (*Plan, error) {
	v := p.proxies[group]
	if v.Type != "Selector" || !slices.Contains(v.All, name) {
		return nil, errSelection
	}
	if v.Now == name {
		return p, nil
	}
	next := *p
	next.File.Nodes = slices.Clone(p.File.Nodes)
	var doc map[string]json.RawMessage
	var out []json.RawMessage
	if json.Unmarshal(p.File.Nodes[0].LocalPolicy, &doc) != nil || json.Unmarshal(doc["custom_outbounds"], &out) != nil {
		return nil, errSelection
	}
	for i, b := range out {
		var g service.Group
		if json.Unmarshal(b, &g) != nil || g.Type != "selector" || g.Tag != group {
			continue
		}
		for _, m := range g.Outbounds {
			if p.name(m) != name {
				continue
			}
			g.Default = m
			out[i], _ = json.Marshal(g)
			doc["custom_outbounds"], _ = json.Marshal(out)
			policy, e := json.Marshal(doc)
			if e != nil {
				return nil, e
			}
			for j := range next.File.Nodes {
				next.File.Nodes[j].LocalPolicy = policy
			}
			if e = next.indexProxies(); e != nil {
				return nil, e
			}
			return &next, nil
		}
	}
	return nil, errSelection
}

type Controller struct {
	server   *http.Server
	current  atomic.Pointer[Plan]
	requests chan Switch
	version  string
}
type Switch struct {
	config        *Plan
	group, member string
	ctx           context.Context
	reply         chan int
}

func OpenController(p *Plan, version string) (*Controller, error) {
	if p.Control.Listen == "" || p.Control.validate() != nil {
		return nil, errControl
	}
	ln, e := net.Listen("tcp", p.Control.Listen)
	if e != nil {
		return nil, e
	}
	c := &Controller{version: version, requests: make(chan Switch, 1)}
	c.Publish(p)
	c.server = &http.Server{Handler: c, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 12 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 4096}
	go c.server.Serve(netutil.LimitListener(ln, 8))
	return c, nil
}
func (c *Controller) Close()                 { c.server.Close() }
func (c *Controller) Publish(p *Plan)        { c.current.Store(p) }
func (c *Controller) Changes() <-chan Switch { return c.requests }

// Runs in the same event loop as SIGHUP and automatic policy reloads.
func (s Switch) Apply(ctx context.Context, c *Controller, p *Plan, host *service.Host) *Plan {
	if p != s.config || s.ctx.Err() != nil || ctx.Err() != nil {
		s.reply <- 409
		return p
	}
	next, e := p.selectMember(s.group, s.member)
	if e != nil {
		s.reply <- 400
		return p
	}
	if next != p {
		if e = host.Replace(ctx, next.File); e != nil {
			s.reply <- 409
			return p
		}
		c.Publish(next)
	}
	s.reply <- 204
	return next
}

func (c *Controller) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := c.current.Load()
	w.Header().Set("Cache-Control", "no-store")
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+p.Control.Secret)) != 1 {
		w.WriteHeader(401)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	path := r.URL.Path
	if r.Method == "GET" {
		switch path {
		case "/version":
			enc.Encode(map[string]string{"version": c.version})
			return
		case "/proxies":
			enc.Encode(map[string]any{"proxies": p.proxies})
			return
		}
	}
	tag, ok := strings.CutPrefix(path, "/proxies/")
	v, found := p.proxies[tag]
	if !ok || !found {
		w.WriteHeader(404)
		return
	}
	if r.Method == "GET" {
		enc.Encode(v)
		return
	}
	if r.Method != "PUT" || v.Type != "Selector" {
		w.WriteHeader(405)
		return
	}
	var b struct {
		Name string `json:"name"`
	}
	data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if e != nil || decode(data, &b, true) != nil || !slices.Contains(v.All, b.Name) {
		w.WriteHeader(400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req := Switch{p, tag, b.Name, ctx, make(chan int, 1)}
	select {
	case c.requests <- req:
	default:
		w.WriteHeader(429)
		return
	}
	select {
	case code := <-req.reply:
		w.WriteHeader(code)
	case <-ctx.Done():
		w.WriteHeader(503)
	}
}
