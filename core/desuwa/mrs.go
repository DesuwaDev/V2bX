package desuwa

import (
	"encoding/binary"
	"errors"
	"math/bits"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DesuwaDev/Desuwa-Core/service"
	"github.com/klauspost/compress/zstd"
)

var errMRS = errors.New("invalid, oversized or unsupported Mihomo MRS rule set")

// Validate each length against remaining bytes before using it. The bitmap
// and IP indexes keep the decompressed data, without expanding it to YAML.
type mrsBytes []byte

func (r *mrsBytes) array(size int) []byte {
	if len(*r) < 8 {
		return nil
	}
	count := binary.BigEndian.Uint64((*r)[:8])
	*r = (*r)[8:]
	if count == 0 || count > uint64(len(*r)/size) {
		*r = nil
		return nil
	}
	n := int(count) * size
	data := (*r)[:n:n]
	*r = (*r)[n:]
	return data
}

func (l *localPolicy) decodeMRS(data []byte, behavior string, budget *int) (singRule, error) {
	limit := min(*budget, 4<<20)
	if limit < 32 || len(data) > 2<<20 {
		return singRule{}, errMRS
	}
	dec, e := zstd.NewReader(nil, zstd.WithDecoderLowmem(true), zstd.WithDecoderConcurrency(1),
		zstd.WithDecoderMaxWindow(4<<20), zstd.WithDecoderMaxMemory(uint64(max(1024, limit))))
	if e != nil {
		return singRule{}, errMRS
	}
	defer dec.Close()
	b, e := dec.DecodeAll(data, nil)
	if e != nil || len(b) > limit {
		return singRule{}, errMRS
	}
	*budget -= len(b)
	return l.readMRS(b, behavior)
}

func (l *localPolicy) readMRS(b []byte, behavior string) (singRule, error) {
	var r singRule
	if len(b) < 22 || string(b[:4]) != "MRS\x01" || binary.BigEndian.Uint64(b[5:13]) == 0 {
		return r, errMRS
	}
	extra := binary.BigEndian.Uint64(b[13:21])
	if extra >= uint64(len(b)-21) || b[21+extra] != 1 {
		return r, errMRS
	}
	input := mrsBytes(b[22+extra:])
	var set service.RouteSet
	var kind string
	switch {
	case b[4] == 0 && behavior == "domain":
		leaves := input.array(8)
		edges := input.array(8)
		labels := input.array(1)
		d := &mrsDomain{leaves: leaves, edges: edges, labels: labels}
		if len(input) != 0 || !d.validate() {
			return r, errMRS
		}
		set.Site = d.match
		kind = "geosite"
	case b[4] == 1 && behavior == "ipcidr":
		data := input.array(32)
		if len(data) == 0 || len(input) != 0 {
			return r, errMRS
		}
		// The wire format stores IPv4 as mapped IPv6, ordered as netip.Addr
		// after unmapping. Binary search uses the same ordering.
		addr := func(i int) netip.Addr { return netip.AddrFrom16([16]byte(data[i : i+16])).Unmap() }
		for i := 0; i < len(data); i += 32 {
			a, z := addr(i), addr(i+16)
			if a.BitLen() != z.BitLen() || a.Compare(z) > 0 || i != 0 && addr(i-16).Compare(a) >= 0 {
				return r, errMRS
			}
		}
		set.IP = func(ip netip.Addr) bool {
			ip = ip.Unmap()
			i := sort.Search(len(data)/32, func(i int) bool { return addr(32*i+16).Compare(ip) >= 0 })
			return 32*i < len(data) && addr(32*i).Compare(ip) <= 0
		}
		kind = "geoip"
	default:
		return r, errMRS
	}
	if l.groups == nil {
		l.groups = service.RouteSets{}
	}
	if len(l.groups) >= 64 {
		return r, errMRS
	}
	name := "_mrs_" + strconv.Itoa(len(l.groups))
	l.groups[kind+":"+name] = set
	if kind == "geosite" {
		r.GeoSite = []string{name}
	} else {
		r.GeoIP = []string{name}
	}
	return r, nil
}

type mrsDomain struct {
	leaves, edges, labels []byte
	starts                []uint32
}

func mrsWord(b []byte, i int) uint64 {
	return binary.BigEndian.Uint64(b[(i>>6)*8:])
}
func mrsBit(b []byte, i int) bool { return (mrsWord(b, i)>>(i&63))&1 != 0 }

// A zero is an edge to the next breadth-first node. A one terminates
// a child list. An unreachable node or missing terminator rejects the file.
func (d *mrsDomain) validate() bool {
	n := len(d.labels)
	if n == 0 || len(d.leaves) != 8*((n+64)/64) || len(d.edges) != 8*((2*n+64)/64) || mrsBit(d.leaves, 0) {
		return false
	}
	d.starts = make([]uint32, 0, n/16+1)
	edge, end, depth := 0, 0, 0
	for node := 0; node <= n; node++ {
		if node > edge {
			return false
		}
		if node > end {
			end = edge
			depth++
			if depth > 255 {
				return false
			}
		}
		if node%16 == 0 {
			d.starts = append(d.starts, uint32(node+edge))
		}
		start := edge
		for !mrsBit(d.edges, edge+node) {
			if edge == n || edge > start && d.labels[edge-1] >= d.labels[edge] {
				return false
			}
			if d.labels[edge] == '+' && (!mrsBit(d.leaves, edge+1) || node == 0 || d.labels[node-1] != '.') {
				return false
			}
			edge++
		}
		if edge == start && !mrsBit(d.leaves, node) {
			return false
		}
	}
	return edge == n
}
func (d *mrsDomain) offset(node int) int {
	pos := int(d.starts[node>>4])
	for k := node & 15; k > 0; {
		word := mrsWord(d.edges, pos) & (^uint64(0) << (pos & 63))
		if c := bits.OnesCount64(word); c < k {
			k -= c
			pos = (pos | 63) + 1
			continue
		}
		for ; k > 1; k-- {
			word &= word - 1
		}
		return pos&^63 + bits.TrailingZeros64(word) + 1
	}
	return pos
}
func (d *mrsDomain) match(key string) bool {
	key = strings.TrimSuffix(key, ".")
	if len(key) == 0 || len(key) > 253 {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] >= utf8.RuneSelf {
			if !utf8.ValidString(key) {
				return false
			}
			// Reversal at the producer is rune-wise.
			b := []byte(strings.ToLower(key))
			for j := 0; j < len(b); {
				_, n := utf8.DecodeRune(b[j:])
				for x, y := j, j+n-1; x < y; x, y = x+1, y-1 {
					b[x], b[y] = b[y], b[x]
				}
				j += n
			}
			key = string(b)
			break
		}
	}
	return d.walk(key, 0, len(key)-1)
}
func (d *mrsDomain) walk(key string, node, i int) bool {
	for i >= 0 {
		c := key[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		child := 0
		for p := d.offset(node); !mrsBit(d.edges, p); p++ {
			label := d.labels[p-node]
			switch label {
			case '+':
				return true
			case '*':
				if c != '.' {
					j := i
					for j >= 0 && key[j] != '.' {
						j--
					}
					if d.walk(key, p-node+1, j) {
						return true
					}
				}
			default:
				if label == c {
					child = p - node + 1
				}
			}
		}
		if child == 0 {
			return false
		}
		node = child
		i--
	}
	return mrsBit(d.leaves, node)
}
