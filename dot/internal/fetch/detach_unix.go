//go:build unix

package fetch

import "syscall"

// detachAttr starts the child in a new session (setsid), so it has no
// controlling terminal and survives the shell that started it.
func detachAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
