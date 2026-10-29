//go:build audit

// Package audit tells the panel where its users' connections go: for each user and client IP, the
// sites they reach (folded to the registrable domain: rr3---sn-x.googlevideo.com is
// googlevideo.com), with connections opened and bytes each way; the connections the node refused
// and why; and each user's most connections at once.
//
// The panel turns it on per node, in a header of its config answers (X-V2bX-Audit: the most sites
// to report per user each time; none or 0: off), so turning it on or off never reloads the node.
// While it is off a connection costs one map lookup. While it is on, a connection costs one more
// map lookup when it opens, and an atomic add per read or write; what is kept is a counter per
// site in use, bounded in all, and it goes to the panel with each traffic report.
package audit

import (
	"cmp"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/InazumaV/V2bX/api/panel"
	"github.com/InazumaV/V2bX/common/audit"
	"github.com/InazumaV/V2bX/module"
	"github.com/InazumaV/V2bX/node"
	log "github.com/sirupsen/logrus"
	"golang.org/x/net/publicsuffix"
)

// Feature is this feature's name, as the panel hears it (module.Register)
const Feature = "audit"

const (
	// the panel's switch, on its config answers
	header = "X-V2bX-Audit"
	// where the reports go
	path = "/api/v1/server/UniProxy/audit"
	// the most sites kept at once, all nodes together; past it, new ones count as "other"
	maxEntries = 20000
	// the most sites per user a panel may ask for
	maxTop = 1000
)

func init() {
	module.Register(Feature, "sing")
	r := newRecorder()
	audit.Set(r)
	panel.OnAnswer(r.answer)
	panel.OnUsers(r.users)
	node.OnNode(r.node)
	node.OnReport(r.report)
	node.OnRemoved(r.removed)
}

// flowKey is one site a user reaches from one IP
type flowKey struct {
	user     string
	source   string
	host     string
	port     uint16
	network  string
	protocol string
}

// entry counts a site's connections and bytes since it was first used; a report sends what came
// after the last one
type entry struct {
	up, down, opens atomic.Int64
	// connections open now; -1 once it is dropped (a connection then takes a new entry)
	active atomic.Int64
	// as far as the panel has heard (only the report touches these)
	sentUp, sentDown, sentOpens int64
}

// userConns is a user's connections open now on a node, and the most at once since the last report
type userConns struct {
	active, peak atomic.Int64
}

type refusedKey struct {
	user, source, host, reason string
}

type nodeState struct {
	id  int
	api atomic.Pointer[panel.Client]
	// sites per user per report; 0: off
	top     atomic.Int64
	flows   sync.Map // flowKey -> *entry
	conns   sync.Map // user -> *userConns
	refMu   sync.Mutex
	refused map[refusedKey]int64
}

type recorder struct {
	nodes sync.Map // tag -> *nodeState
	tops  sync.Map // panel node id -> top, as last heard
	uids  sync.Map // user uuid -> panel user id
	size  atomic.Int64
}

func newRecorder() *recorder {
	return &recorder{}
}

func (r *recorder) state(tag string) *nodeState {
	if s, ok := r.nodes.Load(tag); ok {
		return s.(*nodeState)
	}
	return nil
}

// On is asked for every connection: whether its node records
func (r *recorder) On(tag string) bool {
	s := r.state(tag)
	return s != nil && s.top.Load() > 0
}

// fold is the site a host counts as: a domain as its registrable domain, an IP as itself, a peer of
// BitTorrent as no site at all (they are countless and say nothing)
func fold(host, protocol string) (string, bool) {
	if protocol == "bittorrent" {
		return "", false
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if a, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		return a.WithZone("").String(), true
	}
	if site, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return site, true
	}
	return host, true
}

func (r *recorder) Open(c *audit.Conn) audit.Flow {
	s := r.state(c.Tag)
	if s == nil {
		return nil
	}
	host, keepPort := fold(c.Host, c.Protocol)
	key := flowKey{user: c.User, source: c.Source, host: host, network: c.Network, protocol: c.Protocol}
	if keepPort {
		key.port = c.Port
	}
	e := r.take(s, key)
	u := s.userConns(c.User)
	n := u.active.Add(1)
	for {
		p := u.peak.Load()
		if n <= p || u.peak.CompareAndSwap(p, n) {
			break
		}
	}
	return &flow{entry: e, user: u}
}

// take is the entry a new connection counts in, made if needed (an "other" one past maxEntries)
func (r *recorder) take(s *nodeState, key flowKey) *entry {
	for {
		v, ok := s.flows.Load(key)
		if !ok {
			if r.size.Load() >= maxEntries && key.host != "" {
				key = flowKey{user: key.user, source: key.source, network: key.network}
				continue
			}
			fresh := &entry{}
			if v, ok = s.flows.LoadOrStore(key, fresh); !ok {
				r.size.Add(1)
			}
		}
		e := v.(*entry)
		a := e.active.Load()
		if a < 0 {
			// dropped by a report just now: make way for a new one
			s.flows.CompareAndDelete(key, e)
			continue
		}
		if e.active.CompareAndSwap(a, a+1) {
			e.opens.Add(1)
			return e
		}
	}
}

func (s *nodeState) userConns(user string) *userConns {
	if v, ok := s.conns.Load(user); ok {
		return v.(*userConns)
	}
	v, _ := s.conns.LoadOrStore(user, &userConns{})
	return v.(*userConns)
}

func (r *recorder) Refused(c *audit.Conn, reason string) {
	s := r.state(c.Tag)
	if s == nil {
		return
	}
	host, _ := fold(c.Host, c.Protocol)
	s.refMu.Lock()
	defer s.refMu.Unlock()
	if s.refused == nil {
		s.refused = map[refusedKey]int64{}
	}
	key := refusedKey{user: c.User, source: c.Source, host: host, reason: reason}
	if _, ok := s.refused[key]; !ok && len(s.refused) >= maxEntries/10 {
		key.host = ""
	}
	s.refused[key]++
}

type flow struct {
	entry *entry
	user  *userConns
}

func (f *flow) Up(n int64)   { f.entry.up.Add(n) }
func (f *flow) Down(n int64) { f.entry.down.Add(n) }
func (f *flow) Close() {
	f.entry.active.Add(-1)
	f.user.active.Add(-1)
}

// answer takes the panel's switch from a config answer
func (r *recorder) answer(nodeID int, h http.Header) {
	top, _ := strconv.Atoi(strings.TrimSpace(h.Get(header)))
	top = min(max(top, 0), maxTop)
	r.tops.Store(nodeID, top)
	r.nodes.Range(func(_, v any) bool {
		if s := v.(*nodeState); s.id == nodeID {
			r.turn(s, top)
		}
		return true
	})
}

// turn sets a node's switch; off forgets what it kept
func (r *recorder) turn(s *nodeState, top int) {
	if s.top.Swap(int64(top)) > 0 && top == 0 {
		r.clear(s)
	}
}

func (r *recorder) clear(s *nodeState) {
	s.flows.Range(func(k, _ any) bool {
		if _, ok := s.flows.LoadAndDelete(k); ok {
			r.size.Add(-1)
		}
		return true
	})
	s.refMu.Lock()
	s.refused = nil
	s.refMu.Unlock()
}

func (r *recorder) users(_ int, list []panel.UserInfo) {
	for _, u := range list {
		r.uids.Store(u.Uuid, u.Id)
	}
}

func (r *recorder) node(tag string, api *panel.Client) {
	v, _ := r.nodes.LoadOrStore(tag, &nodeState{id: api.NodeId})
	s := v.(*nodeState)
	s.api.Store(api)
	if top, ok := r.tops.Load(api.NodeId); ok {
		r.turn(s, top.(int))
	}
}

func (r *recorder) removed(tag string) {
	if v, ok := r.nodes.LoadAndDelete(tag); ok {
		r.clear(v.(*nodeState))
	}
}

// Report is what goes to the panel: rows of plain values, to keep it small
type Report struct {
	// user id, client IP, site, port, tcp/udp, sniffed protocol, connections opened, up, down
	Flows [][]any `json:"flows"`
	// user id, client IP, site, why, how many
	Refused [][]any `json:"refused"`
	// user id -> most connections open at once since the last report
	Peaks map[int]int64 `json:"peaks"`
}

type sending struct {
	e                  *entry
	up, down, opens    int64
	dUp, dDown, dOpens int64
	uid                int
	key                flowKey
}

func (r *recorder) uid(user string) int {
	if v, ok := r.uids.Load(user); ok {
		return v.(int)
	}
	return 0
}

// collect takes what came since the last report; commit marks it heard once the panel has it
func (r *recorder) collect(s *nodeState) (report Report, commit func()) {
	top := int(s.top.Load())
	byUser := map[int][]sending{}
	var unknown []sending
	s.flows.Range(func(k, v any) bool {
		e, key := v.(*entry), k.(flowKey)
		up, down, opens := e.up.Load(), e.down.Load(), e.opens.Load()
		d := sending{e: e, up: up, down: down, opens: opens, dUp: up - e.sentUp, dDown: down - e.sentDown, dOpens: opens - e.sentOpens, key: key}
		if d.dUp == 0 && d.dDown == 0 && d.dOpens == 0 {
			// nothing new and no connection open: let it go
			if e.active.CompareAndSwap(0, -1) {
				s.flows.CompareAndDelete(k, e)
				r.size.Add(-1)
			}
			return true
		}
		if d.uid = r.uid(key.user); d.uid == 0 {
			// a user the node doesn't know (yet): nothing to tell, but counted as told
			unknown = append(unknown, d)
			return true
		}
		byUser[d.uid] = append(byUser[d.uid], d)
		return true
	})

	sent := unknown
	for uid, list := range byUser {
		slices.SortFunc(list, func(a, b sending) int {
			return cmp.Compare(b.dUp+b.dDown, a.dUp+a.dDown)
		})
		// past the top ones, what is left of each IP goes as one row with no site
		other := map[[2]string][3]int64{}
		for i, d := range list {
			sent = append(sent, d)
			if i < top {
				report.Flows = append(report.Flows, []any{uid, d.key.source, d.key.host, d.key.port, d.key.network, d.key.protocol, d.dOpens, d.dUp, d.dDown})
				continue
			}
			k := [2]string{d.key.source, d.key.network}
			o := other[k]
			other[k] = [3]int64{o[0] + d.dOpens, o[1] + d.dUp, o[2] + d.dDown}
		}
		for k, o := range other {
			report.Flows = append(report.Flows, []any{uid, k[0], "", 0, k[1], "", o[0], o[1], o[2]})
		}
	}

	s.refMu.Lock()
	refused := s.refused
	s.refused = nil
	s.refMu.Unlock()
	for k, n := range refused {
		if uid := r.uid(k.user); uid != 0 {
			report.Refused = append(report.Refused, []any{uid, k.source, k.host, k.reason, n})
		}
	}

	report.Peaks = map[int]int64{}
	s.conns.Range(func(k, v any) bool {
		u := v.(*userConns)
		active := u.active.Load()
		peak := u.peak.Swap(active)
		if uid := r.uid(k.(string)); uid != 0 && peak > 0 {
			report.Peaks[uid] = max(report.Peaks[uid], peak)
		}
		if active == 0 && peak == 0 {
			s.conns.CompareAndDelete(k, u)
		}
		return true
	})

	return report, func() {
		for _, d := range sent {
			d.e.sentUp, d.e.sentDown, d.e.sentOpens = d.up, d.down, d.opens
		}
	}
}

// report sends what came since the last report, after the node's traffic report
func (r *recorder) report(tag string, _ *panel.Client) {
	s := r.state(tag)
	if s == nil || s.top.Load() == 0 {
		return
	}
	api := s.api.Load()
	if api == nil {
		return
	}
	report, commit := r.collect(s)
	if len(report.Flows) == 0 && len(report.Refused) == 0 && len(report.Peaks) == 0 {
		return
	}
	if err := api.Post(path, report); err != nil {
		// the flows go again with the next report; the refusals and peaks of this one are gone
		log.WithFields(log.Fields{"tag": tag, "err": err}).Info("Report audit failed")
		return
	}
	commit()
	log.WithField("tag", tag).Debugf("Reported %d flows, %d refusals", len(report.Flows), len(report.Refused))
}
