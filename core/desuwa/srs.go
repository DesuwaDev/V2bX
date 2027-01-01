package desuwa

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"sort"

	"github.com/DesuwaDev/Desuwa-Core/service"
	"github.com/sagernet/sing/common/domain"
)

var errSRS = errors.New("invalid, oversized or unsupported binary rule set")

// SRS versions 1-5 use a zlib stream and length-prefixed records. Verify
// counts before allocating. Leave large domain sets in their succinct form.
type srsReader struct {
	*bytes.Reader
	raw          []byte
	policy       *localPolicy
	nodes, items int
}

func (l *localPolicy) binaryRules(b []byte, budget *int) ([]singRule, error) {
	if len(b) < 5 || string(b[:3]) != "SRS" || b[3] < 1 || b[3] > 5 {
		return nil, errSRS
	}
	compressed := bytes.NewReader(b[4:])
	zr, e := zlib.NewReader(compressed)
	if e != nil {
		return nil, errSRS
	}
	defer zr.Close()
	raw, e := io.ReadAll(io.LimitReader(zr, int64(min(*budget, 4<<20))+1))
	if e != nil || len(raw) > min(*budget, 4<<20) || compressed.Len() != 0 {
		return nil, errSRS
	}
	*budget -= len(raw)
	r := srsReader{Reader: bytes.NewReader(raw), raw: raw, policy: l}
	rules, e := r.rules(0)
	if e != nil || r.Len() != 0 {
		return nil, errSRS
	}
	return rules, nil
}
func (r *srsReader) count(max int) (int, error) {
	n, e := binary.ReadUvarint(r)
	if e != nil || n > uint64(max) || n > uint64(r.Len()) {
		return 0, errSRS
	}
	return int(n), nil
}
func (r *srsReader) rules(depth int) ([]singRule, error) {
	n, e := r.count(256)
	if e != nil || n == 0 || depth > 7 || r.nodes+n > 1024 {
		return nil, errSRS
	}
	r.nodes += n
	list := make([]singRule, n)
	for i := range list {
		item := &list[i]
		kind, e := r.ReadByte()
		if e != nil {
			return nil, errSRS
		}
		switch kind {
		case 0:
			if err := r.fields(item); err != nil {
				return nil, err
			}
		case 1:
			mode, e := r.ReadByte()
			if e != nil || mode > 1 {
				return nil, errSRS
			}
			item.Type = "logical"
			item.Mode = []string{"and", "or"}[mode]
			if item.Rules, e = r.rules(depth + 1); e != nil {
				return nil, e
			}
		default:
			return nil, errSRS
		}
		inverse, e := r.ReadByte()
		if e != nil || inverse > 1 {
			return nil, errSRS
		}
		item.Invert = inverse == 1
	}
	return list, nil
}
func (r *srsReader) fields(item *singRule) error {
	var seen uint16
	for {
		k, e := r.ReadByte()
		if e != nil {
			return errSRS
		}
		if k == 255 {
			return nil
		}
		if k == 0 || k > 10 || seen&(1<<k) != 0 {
			return errSRS
		}
		seen |= 1 << k
		switch k {
		case 2:
			matcher, e := r.matcher()
			if e != nil {
				return e
			}
			name, e := r.add("geosite", service.RouteSet{Site: matcher.Match})
			if e != nil {
				return e
			}
			item.GeoSite = []string{name}
		case 5, 6:
			ranges, e := r.ranges()
			if e != nil {
				return e
			}
			if k == 5 {
				for _, span := range ranges {
					for ip := span.lo; ip.IsValid() && ip.Compare(span.hi) <= 0; {
						if len(item.SourceIP) >= 2048 {
							return errSRS
						}
						// Find the largest aligned prefix wholly inside the span.
						bits := ip.BitLen()
						last := ip
						for bits > 0 {
							p := netip.PrefixFrom(ip, bits-1).Masked()
							if p.Addr() != ip {
								break
							}
							buf := last.As16()
							offset := ip.BitLen() - bits
							buf[15-offset/8] |= 1 << (offset % 8)
							end := netip.AddrFrom16(buf)
							if ip.Is4() {
								end = end.Unmap()
							}
							if end.Compare(span.hi) > 0 {
								break
							}
							bits--
							last = end
						}
						item.SourceIP = append(item.SourceIP, netip.PrefixFrom(ip, bits).String())
						ip = last.Next()
					}
				}
			} else {
				name, e := r.add("geoip", service.RouteSet{IP: func(ip netip.Addr) bool {
					i := sort.Search(len(ranges), func(i int) bool { return ranges[i].hi.Compare(ip) >= 0 })
					return i < len(ranges) && ranges[i].lo.Compare(ip) <= 0
				}})
				if e != nil {
					return e
				}
				item.GeoIP = []string{name}
			}
		case 7, 9:
			n, e := r.count(2048)
			if e != nil || n == 0 || 2*n > r.Len() {
				return errSRS
			}
			ports := make([]uint16, n)
			if binary.Read(r, binary.BigEndian, ports) != nil {
				return errSRS
			}
			if k == 7 {
				item.SourcePort = ports
			} else {
				item.Port = ports
			}
		default:
			n, e := r.count(2048)
			if e != nil || n == 0 || n+r.items > 8192 {
				return errSRS
			}
			r.items += n
			list := make([]string, n)
			for i := range list {
				size, e := r.count(1024)
				if e != nil || size == 0 {
					return errSRS
				}
				start := len(r.raw) - r.Len()
				list[i] = string(r.raw[start : start+size])
				r.Seek(int64(size), io.SeekCurrent)
			}
			switch k {
			case 1:
				item.Network = list
			case 3:
				item.Keyword = list
			case 4:
				item.Regex = list
			case 8:
				item.SourceRange = list
			case 10:
				item.Range = list
			default:
				return errSRS
			}
		}
	}
}
func (r *srsReader) add(kind string, set service.RouteSet) (string, error) {
	if r.policy.groups == nil {
		r.policy.groups = service.RouteSets{}
	}
	if len(r.policy.groups) >= 64 {
		return "", errSRS
	}
	name := fmt.Sprintf("_srs_%d", len(r.policy.groups))
	r.policy.groups[kind+":"+name] = set
	return name, nil
}
func (r *srsReader) matcher() (*domain.Matcher, error) {
	start := len(r.raw) - r.Len()
	v, err := r.ReadByte()
	if err != nil || v != 0 {
		return nil, errSRS
	}
	for _, size := range []int{8, 8, 1} {
		count, e := r.count((2 << 20) / size)
		if e != nil || count*size > r.Len() {
			return nil, errSRS
		}
		r.Seek(int64(count*size), io.SeekCurrent)
	}
	raw := r.raw[start : len(r.raw)-r.Len()]
	return domain.ReadMatcher(bytes.NewReader(raw))
}

type srsSpan struct{ lo, hi netip.Addr }

func (r *srsReader) ranges() ([]srsSpan, error) {
	v, e := r.ReadByte()
	var n uint64
	if e != nil || v != 1 || binary.Read(r, binary.BigEndian, &n) != nil || n == 0 || n > 65536 || int(n)*10 > r.Len() {
		return nil, errSRS
	}
	spans := make([]srsSpan, n)
	for i := range spans {
		pair := &spans[i]
		for _, addr := range []*netip.Addr{&pair.lo, &pair.hi} {
			size, e := r.count(16)
			if e != nil || size != 4 && size != 16 {
				return nil, errSRS
			}
			start := len(r.raw) - r.Len()
			*addr, _ = netip.AddrFromSlice(r.raw[start : start+size])
			if addr.Is4In6() {
				return nil, errSRS
			}
			r.Seek(int64(size), io.SeekCurrent)
		}
		if pair.lo.BitLen() != pair.hi.BitLen() || pair.lo.Compare(pair.hi) > 0 || i > 0 && spans[i-1].hi.Compare(pair.lo) >= 0 {
			return nil, errSRS
		}
	}
	return spans, nil
}
