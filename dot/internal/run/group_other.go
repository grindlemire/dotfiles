//go:build !unix

package run

import "os/exec"

func ownGroup(c *exec.Cmd) {}
