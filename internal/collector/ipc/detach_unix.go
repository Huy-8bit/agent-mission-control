//go:build unix

package ipc

import (
	"os/exec"
	"syscall"
)

// Detach gives the process its own session, so that it outlives the terminal and its parent.
func Detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
