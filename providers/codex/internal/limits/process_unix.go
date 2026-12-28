//go:build !windows

package limits

import (
	"os/exec"
	"syscall"
)

// ownGroup puts the process in its own group, so that all its children can be stopped.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func killTree(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
