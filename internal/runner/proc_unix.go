//go:build unix

// proc_unix.go holds setProcessGroup.

package runner

import (
	"os/exec"
	"syscall"
	"time"
)

// setProcessGroup puts the shell in its own group, so a timeout kills the
// pipeline it started and not only the shell.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
}
