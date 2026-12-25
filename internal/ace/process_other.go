//go:build !windows

package ace

import "os/exec"

func configureHiddenWindow(cmd *exec.Cmd) {
	// No Windows console window exists on non-Windows platforms.
}
