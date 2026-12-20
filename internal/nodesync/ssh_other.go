//go:build !windows

package nodesync

import "os/exec"

func hideWindow(*exec.Cmd) {}
