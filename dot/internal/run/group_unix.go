//go:build unix

package run

import (
	"os/exec"
	"syscall"
)

// ownGroup starts c in a process group of its own, away from the terminal's
// foreground group: a child that opens /dev/tty to prompt is stopped instead
// of waiting for keys or changing the terminal under dots. Cancelling kills
// the whole group, helpers included.
func ownGroup(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error {
		return syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
	}
}
