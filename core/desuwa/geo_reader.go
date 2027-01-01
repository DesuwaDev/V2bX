package desuwa

import (
	"bufio"
	"encoding/binary"
	"io"
	"os"
	"strings"
)

// Walk length-delimited protobuf records in a bounded section. Reader
// offsets include prefetched bytes, so subtract Buffered before seeking.
// Unknown fields are skipped without materializing their contents.
type geoReader struct {
	br  *bufio.Reader
	buf []byte
}

func (r *geoReader) walk(src *io.SectionReader, visit func(id uint64, offset, size int64, value uint64) error) error {
	r.br.Reset(src)
	pos := func() int64 { n, _ := src.Seek(0, io.SeekCurrent); return n - int64(r.br.Buffered()) }
	for pos() < src.Size() {
		tag, e := binary.ReadUvarint(r.br)
		if e != nil || tag>>3 == 0 || tag>>3 > 1<<29-1 {
			return errGeo
		}
		n, e := binary.ReadUvarint(r.br)
		if e != nil {
			return errGeo
		}
		switch tag & 7 {
		case 0:
			if e = visit(tag>>3, -1, 0, n); e != nil {
				return e
			}
		case 2:
			off := pos()
			if n > uint64(src.Size()-off) {
				return errGeo
			}
			if e = visit(tag>>3, off, int64(n), 0); e != nil {
				return e
			}
			if int64(r.br.Buffered()) >= int64(n) {
				if _, e = r.br.Discard(int(n)); e != nil {
					return e
				}
			} else {
				if _, e = src.Seek(off+int64(n), io.SeekStart); e != nil {
					return e
				}
				r.br.Reset(src)
			}
		default:
			return errGeo
		}
	}
	return nil
}

// Read one entry at a time, even if a country has a very large list. A
// label is not required to precede its records. Re-scan selected groups only.
func geoRecords(f *os.File, label string, visit func([]byte) error) error {
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 64<<20 {
		return errGeo
	}
	outer := geoReader{br: bufio.NewReaderSize(nil, 4096)}
	inner := geoReader{br: bufio.NewReaderSize(nil, 16384), buf: make([]byte, 4096)}
	return outer.walk(io.NewSectionReader(f, 0, st.Size()), func(id uint64, start, size int64, _ uint64) error {
		if id != 1 {
			return nil
		}
		if start < 0 {
			return errGeo
		}
		section := io.NewSectionReader(f, start, size)
		read := func(offset, n int64) ([]byte, error) {
			if offset < 0 || n > 65536 {
				return nil, errGeo
			}
			if n > int64(cap(inner.buf)) {
				inner.buf = make([]byte, n)
			}
			b := inner.buf[:n]
			if inner.br.Buffered() >= int(n) {
				return inner.br.Peek(int(n))
			}
			if _, e := section.ReadAt(b, offset); e != nil {
				return nil, e
			}
			return b, nil
		}
		selected := false
		if e := inner.walk(section, func(k uint64, off, n int64, x uint64) error {
			if k != 1 {
				return nil
			}
			b, e := read(off, n)
			if e != nil {
				return e
			}
			selected = strings.EqualFold(string(b), label)
			return nil
		}); e != nil || !selected {
			return e
		}
		if _, e := section.Seek(0, io.SeekStart); e != nil {
			return e
		}
		return inner.walk(section, func(k uint64, off, n int64, x uint64) error {
			if k == 3 && x != 0 {
				return errGeo
			}
			if k != 2 {
				return nil
			}
			b, e := read(off, n)
			if e != nil {
				return e
			}
			return visit(b)
		})
	})
}
