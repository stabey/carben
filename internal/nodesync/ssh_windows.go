package nodesync

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps Windows from opening a console window for ssh, which a
// program without one of its own would get.
func hideWindow(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
