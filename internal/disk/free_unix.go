//go:build !windows

package disk

import "syscall"

func free(dir string) (int64, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(dir, &s); err != nil {
		return 0, err
	}
	return int64(s.Bavail) * int64(s.Bsize), nil
}

func device(dir string) (uint64, bool) {
	var s syscall.Stat_t
	if err := syscall.Stat(dir, &s); err != nil {
		return 0, false
	}
	return uint64(s.Dev), true
}

func same(a, b string) bool {
	x, ok := device(a)
	y, also := device(b)
	return ok && also && x == y
}
