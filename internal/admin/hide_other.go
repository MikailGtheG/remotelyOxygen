//go:build !windows

package admin

import "os/exec"

func hide(*exec.Cmd) {}
