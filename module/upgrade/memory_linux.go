package upgrade

import (
	"errors"
	"github.com/DesuwaDev/Desuwa-Core/service"
	"golang.org/x/sys/unix"
	"path/filepath"
)

// Updates run alongside the serving process. Keep a separate allowance for
// verification and the short-lived version probe. Only RAM-backed staging
// needs to hold the complete download and the executable in the cgroup.
func stagingLimit(path string, limit int64) (int64, error) {
	var fs unix.Statfs_t
	if e := unix.Statfs(filepath.Dir(path), &fs); e != nil {
		return 0, e
	}
	room := service.AvailableMemory()
	if room < 4<<20 {
		return 0, errors.New("insufficient memory to stage update")
	}
	if fs.Type == unix.TMPFS_MAGIC || fs.Type == unix.RAMFS_MAGIC {
		return int64(min(uint64(limit), room-(4<<20))), nil
	}
	return limit, nil
}
