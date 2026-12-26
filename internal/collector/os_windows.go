//go:build windows

package collector

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

type lockFile struct{ h syscall.Handle }

func acquireLock(path string) (*lockFile, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Share mode 0: a second open fails while this one lives.
	h, err := syscall.CreateFile(p, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, errors.New("a collector is already running here (see amc-collector status)")
	}
	return &lockFile{h}, nil
}

func (l *lockFile) release() { _ = syscall.CloseHandle(l.h) }

func ownDir(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.IsDir()
}

func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// Windows has no signal for a polite stop of another process group.
func interrupt(pid int) error      { return terminateGroup(pid) }
func terminateGroup(pid int) error { return taskkill(pid) }
func killGroup(pid int) error      { return taskkill(pid) }

func taskkill(pid int) error {
	return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run()
}

func processStart(int) string { return "" }
func rssBytes() int64         { return 0 }
