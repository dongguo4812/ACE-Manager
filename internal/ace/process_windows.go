//go:build windows

package ace

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

func configureHiddenWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}
