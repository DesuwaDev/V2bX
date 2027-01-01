package desuwa

import (
	"fmt"
	"os"
	"strings"
	"syscall"
)

// Observe atomic editor replacements as well as writes to included files.
func Stamp(paths []string) string {
	var s strings.Builder
	for _, path := range paths {
		f, e := os.Stat(path)
		if e != nil {
			s.WriteString("missing;")
			continue
		}
		var inode uint64
		if t, ok := f.Sys().(*syscall.Stat_t); ok {
			inode = t.Ino
		}
		fmt.Fprintf(&s, "%d:%d:%d;", inode, f.ModTime().UnixNano(), f.Size())
	}
	return s.String()
}
