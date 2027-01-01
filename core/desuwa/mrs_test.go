package desuwa

import (
	"encoding/binary"
	"fmt"
	"github.com/klauspost/compress/zstd"
	"net/netip"
	"testing"
)

func TestMRSIndexes(t *testing.T) {
	// A single deep path crosses several index and bitmap boundaries.
	for n := 1; n <= 253; n++ {
		key := ""
		b := make([]byte, 22)
		copy(b, "MRS\x01")
		b[12], b[21] = 1, 1
		b = binary.BigEndian.AppendUint64(b, uint64(n/64+1))
		for j := 0; j <= n/64; j++ {
			word := uint64(0)
			if j == n/64 {
				word = 1 << (n % 64)
			}
			b = binary.BigEndian.AppendUint64(b, word)
		}
		b = binary.BigEndian.AppendUint64(b, uint64(2*n/64+1))
		for j := 0; j <= 2*n/64; j++ {
			var word uint64
			for k := 0; k < 64; k++ {
				i := 64*j + k
				if i < 2*n && i%2 == 1 || i == 2*n {
					word |= 1 << k
				}
			}
			b = binary.BigEndian.AppendUint64(b, word)
		}
		b = binary.BigEndian.AppendUint64(b, uint64(n))
		for j := 0; j < n; j++ {
			ch := byte('a' + j%25)
			b = append(b, ch)
			key = string(ch) + key
		}
		var l localPolicy
		r, e := l.readMRS(b, "domain")
		if e != nil {
			t.Fatalf("length %d %v", n, e)
		}
		fn := l.groups["geosite:"+r.GeoSite[0]].Site
		if !fn(key) || fn(key[:len(key)-1]) || fn("z"+key) {
			t.Fatal("domain mismatch", n)
		}
		if n != 80 {
			continue
		}
		for i := 0; i < len(b); i++ {
			if _, e := new(localPolicy).readMRS(b[:i], "domain"); e == nil {
				t.Fatal("truncation", i)
			}
		}
		for i := range b {
			b[i] ^= 255
			other := new(localPolicy)
			if _, e := other.readMRS(b, "domain"); e == nil {
				for _, set := range other.groups {
					set.Site(key)
				}
			}
			b[i] ^= 255
		}
	}
}
func TestMRSRanges(t *testing.T) {
	b := make([]byte, 30)
	copy(b, "MRS\x01")
	b[4], b[12], b[21], b[29] = 1, 2, 1, 2
	for _, s := range []string{"1.1.1.0", "1.1.1.255", "2001:db8::", "2001:db8::ffff"} {
		a := netip.MustParseAddr(s).As16()
		b = append(b, a[:]...)
	}
	z, e := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if e != nil {
		t.Fatal(e)
	}
	data := z.EncodeAll(b, nil)
	z.Close()
	budget := len(b)
	var l localPolicy
	r, e := l.decodeMRS(data, "ipcidr", &budget)
	if e != nil || budget != 0 {
		t.Fatal(e, budget)
	}
	f := l.groups["geoip:"+r.GeoIP[0]].IP
	for _, s := range []string{"1.1.1.0", "1.1.1.255", "2001:db8::10"} {
		if !f(netip.MustParseAddr(s)) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"1.1.2.0", "1.1.0.255", "2001:db9::10"} {
		if f(netip.MustParseAddr(s)) {
			t.Fatal(s)
		}
	}
	for _, sample := range [][]byte{b[:len(b)-1], append(b, 0), b[1:]} {
		if _, e := new(localPolicy).readMRS(sample, "ipcidr"); e == nil {
			t.Fatal("accepted invalid range data")
		}
	}
	if _, e := l.readMRS(b, "domain"); e == nil {
		t.Fatal("mismatched behavior")
	}
	for _, limit := range []int{0, 31, len(b) - 1} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			if _, e := new(localPolicy).decodeMRS(data, "ipcidr", &limit); e == nil {
				t.Fatal("budget")
			}
		})
	}
}
