// Package audit is what the cores tell about the connections they route: where each goes and how
// much it carries, and which ones they refuse. A compiled-in feature (module/audit) keeps it for the
// panel; without one, or while the panel hasn't turned it on for the node, nothing is kept and a
// connection costs one check.
package audit

import "sync/atomic"

// Why a core refused a connection
const (
	// over the user's device, IP or connection limit
	RefusedLimit = "limit"
	// a destination the panel's rules block
	RefusedDomain = "domain"
	// a protocol the panel's rules block
	RefusedProtocol = "protocol"
)

// Conn is a connection as the core routes it
type Conn struct {
	// the node's tag
	Tag string
	// the user's name on the node (its uuid)
	User string
	// the client's IP
	Source string
	// where it goes: the sniffed domain, else the domain or IP asked for
	Host string
	Port uint16
	// tcp or udp
	Network string
	// what the core sniffed: tls, http, quic, bittorrent, dns...; empty when nothing
	Protocol string
}

// Flow counts one connection's bytes until it closes. Up and Down may be called from different
// goroutines; Close is called once.
type Flow interface {
	// from the client
	Up(n int64)
	// to the client
	Down(n int64)
	Close()
}

// Recorder keeps what the cores tell
type Recorder interface {
	// Open starts counting a connection; nil when it isn't recorded
	Open(c *Conn) Flow
	Refused(c *Conn, reason string)
	// On says whether the node with that tag records at all, before a core builds its Conn
	On(tag string) bool
}

type holder struct{ Recorder }

var current atomic.Pointer[holder]

// Set makes r the recorder (module/audit, from init())
func Set(r Recorder) {
	current.Store(&holder{r})
}

func recorder(tag string) Recorder {
	if h := current.Load(); h != nil && h.On(tag) {
		return h.Recorder
	}
	return nil
}

// On says whether the node with that tag records, so a core builds a Conn only when it does
func On(tag string) bool {
	return recorder(tag) != nil
}

// Open starts counting a connection; nil when nothing records it
func Open(c *Conn) Flow {
	if r := recorder(c.Tag); r != nil {
		return r.Open(c)
	}
	return nil
}

// Refused tells of a connection the core refused
func Refused(c *Conn, reason string) {
	if r := recorder(c.Tag); r != nil {
		r.Refused(c, reason)
	}
}
