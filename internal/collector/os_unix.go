//go:build unix

package collector

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type lockFile struct{ f *os.File }

func acquireLock(path string) (*lockFile, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("a collector is already running here (see amc-collector status)")
	}
	return &lockFile{f}, nil
}

// release unlocks explicitly: a child that is being started may still hold a copy of the
// descriptor, and closing ours would then not free the lock.
func (l *lockFile) release() {
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	l.f.Close()
}

// ownDir reports whether path is a real directory of this user that others cannot enter.
func ownDir(path string) bool {
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0o077 != 0 {
		return false
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(s.Uid) == os.Getuid()
}

// ownGroup puts the process in its own group, so that all its children can be stopped.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func interrupt(pid int) error      { return syscall.Kill(pid, syscall.SIGINT) }
func terminateGroup(pid int) error { return syscall.Kill(-pid, syscall.SIGTERM) }
func killGroup(pid int) error      { return syscall.Kill(-pid, syscall.SIGKILL) }

// processStart identifies a process across a collector restart. PIDs are reused; a PID
// with the same start time is the same process.
func processStart(pid int) string {
	return ps(pid, "lstart=")
}

func rssBytes() int64 {
	kb, err := strconv.ParseInt(ps(os.Getpid(), "rss="), 10, 64)
	if err != nil {
		return 0
	}
	return kb << 10
}

func ps(pid int, field string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ps", "-o", field, "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	b, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
