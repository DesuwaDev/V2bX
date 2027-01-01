//go:build !linux

package upgrade

func stagingLimit(_ string, limit int64) (int64, error) { return limit, nil }
