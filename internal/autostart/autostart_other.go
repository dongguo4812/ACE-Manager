//go:build !windows

package autostart

import "fmt"

func SetLaunchAtLogin(bool) error {
	return fmt.Errorf("开机自启动目前仅支持 Windows")
}
