//go:build !unix

package fetch

import "syscall"

func detachAttr() *syscall.SysProcAttr { return nil }
