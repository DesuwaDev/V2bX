package desuwa

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

func TestStreamGeoRecords(t *testing.T) {
	field := func(id protowire.Number, data []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, id, protowire.BytesType), data)
	}
	walk := func(t *testing.T, data []byte, visit func([]byte) error) error {
		t.Helper()
		f, e := os.Open(fixture(t, t.TempDir(), "geo.dat", string(data)))
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		return geoRecords(f, "cn", visit)
	}
	label := field(1, []byte("CN"))
	large := bytes.Repeat([]byte("c"), 19001)
	group := append(field(2, large), label...)
	group = append(group, field(2, []byte("after"))...)
	// Skip an unrelated group and a large unknown field. The country
	// label may follow a record larger than the read-ahead buffer.
	src := field(1, append(field(1, []byte("other")), field(2, large)...))
	src = append(src, field(20, large)...)
	src = append(src, field(1, group)...)
	var records [][]byte
	if e := walk(t, src, func(b []byte) error {
		records = append(records, bytes.Clone(b))
		return nil
	}); e != nil || len(records) != 2 || !bytes.Equal(records[0], large) || string(records[1]) != "after" {
		t.Fatalf("read %d records: %v", len(records), e)
	}
	stop := errors.New("stop")
	if e := walk(t, src, func([]byte) error { return stop }); !errors.Is(e, stop) {
		t.Fatalf("lost error: %v", e)
	}
	for _, data := range [][]byte{
		src[:len(src)-1], {0}, {10, 0x80}, {10, 1, 10},
		field(1, append(bytes.Clone(label), 18, 2, 0)),
		field(1, append(bytes.Clone(label), field(2, make([]byte, 65537))...)),
		field(1, append(bytes.Clone(label), 24, 1)),
	} {
		if e := walk(t, data, func([]byte) error { return nil }); !errors.Is(e, errGeo) {
			t.Fatalf("invalid %d-byte input: %v", len(data), e)
		}
	}
}
