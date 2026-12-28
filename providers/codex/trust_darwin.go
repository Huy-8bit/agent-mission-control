package codex

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"
)

// diskPath gives the path as the disk has it. The file system finds a directory also by a
// name in other letters, and Codex then looks for the name on the disk.
func diskPath(dir string) (string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var buf [4096]byte // more than PATH_MAX
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_GETPATH, uintptr(unsafe.Pointer(&buf[0]))); e != 0 {
		return "", e
	}
	n := bytes.IndexByte(buf[:], 0)
	return string(buf[:max(n, 0)]), nil
}
