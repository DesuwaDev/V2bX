package desuwa

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/DesuwaDev/Desuwa-Core/service"
	"google.golang.org/protobuf/encoding/protowire"
)

type matcher func(string, netip.Addr) bool

var errGeo = errors.New("invalid or unsupported local Geo entry")

// Visit one protobuf layer without loading an Xray runtime. Never read a
// filename supplied by a panel. Only two operator-owned .dat files are used.
func fields(b []byte, visit func(int, []byte, uint64) error) error {
	for len(b) > 0 {
		id, t, n := protowire.ConsumeTag(b)
		if n < 0 {
			return errGeo
		}
		b = b[n:]
		var v []byte
		var num uint64
		switch t {
		case protowire.BytesType:
			v, n = protowire.ConsumeBytes(b)
		case protowire.VarintType:
			num, n = protowire.ConsumeVarint(b)
		default:
			return errGeo
		}
		if n < 0 {
			return errGeo
		}
		if err := visit(int(id), v, num); err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}
func (p *Plan) matcher(dir, key string) (matcher, error) {
	if key == "*" || key == "all" {
		return func(string, netip.Addr) bool { return true }, nil
	}
	if prefix, e := netip.ParsePrefix(key); e == nil {
		return func(_ string, a netip.Addr) bool { return prefix.Contains(a) }, nil
	}
	if ip, e := netip.ParseAddr(key); e == nil {
		return func(_ string, a netip.Addr) bool { return a == ip }, nil
	}
	typ, label, _ := strings.Cut(strings.ToLower(key), ":")
	if typ != "geoip" && typ != "geosite" {
		return nil, errors.New("unsupported ACL matcher")
	}
	file := filepath.Join(dir, typ+".dat")
	if m := p.geo[file+"#"+label]; m != nil {
		return m, nil
	}
	f, e := os.Open(file)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, (64<<20)+1))
	if e != nil || len(b) > 64<<20 {
		return nil, errGeo
	}
	var ranges []netip.Prefix
	names := make(map[string]bool)
	var regex []*regexp.Regexp
	var keywords []string
	e = fields(b, func(id int, group []byte, _ uint64) error {
		if id != 1 {
			return nil
		}
		tag := false
		if e := fields(group, func(i int, v []byte, x uint64) error {
			if i == 1 {
				tag = strings.EqualFold(string(v), label)
			}
			return nil
		}); e != nil || !tag {
			return e
		}
		return fields(group, func(i int, item []byte, x uint64) error {
			if i == 3 && x != 0 {
				return errGeo
			}
			if i != 2 {
				return nil
			}
			var data []byte
			var code uint64
			if e := fields(item, func(j int, v []byte, x uint64) error {
				if typ == "geoip" {
					if j == 1 {
						data = v
					}
					if j == 2 {
						code = x
					}
				} else {
					if j == 2 {
						data = v
					}
					if j == 1 {
						code = x
					}
				}
				return nil
			}); e != nil {
				return e
			}
			if typ == "geoip" {
				ip, ok := netip.AddrFromSlice(data)
				if !ok || code > uint64(ip.BitLen()) || len(ranges) > 250000 {
					return errGeo
				}
				ranges = append(ranges, netip.PrefixFrom(ip, int(code)).Masked())
				return nil
			}
			if len(data) == 0 || len(data) > 2048 || len(names) > 250000 {
				return errGeo
			}
			s := strings.ToLower(string(data))
			switch code {
			case 0:
				keywords = append(keywords, s)
			case 1:
				r, err := regexp.Compile(string(data))
				if err != nil || len(regex) > 1024 {
					return errGeo
				}
				regex = append(regex, r)
			case 2:
				names[s] = true
			case 3:
				names["="+s] = true
			default:
				return errGeo
			}
			return nil
		})
	})
	if e != nil {
		return nil, e
	}
	if len(ranges)+len(names)+len(regex)+len(keywords) == 0 {
		return nil, fmt.Errorf("missing Geo group %s", key)
	}
	var match matcher
	if typ == "geoip" {
		contains := service.PrefixIndex(ranges)
		match = func(_ string, ip netip.Addr) bool { return ip.IsValid() && contains(ip) }
	} else {
		match = func(name string, _ netip.Addr) bool {
			if name == "" {
				return false
			}
			if names["="+name] {
				return true
			}
			for suffix := name; suffix != ""; {
				if names[suffix] {
					return true
				}
				_, suffix, _ = strings.Cut(suffix, ".")
			}
			for _, word := range keywords {
				if strings.Contains(name, word) {
					return true
				}
			}
			for _, r := range regex {
				if r.MatchString(name) {
					return true
				}
			}
			return false
		}
	}
	if p.geo == nil {
		p.geo = map[string]matcher{}
	}
	p.geo[file+"#"+label] = match
	p.Paths = append(p.Paths, file)
	return match, nil
}
