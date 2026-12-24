//go:build !windows

package main

import "fmt"

func setLaunchAtLogin(bool) error {
	return fmt.Errorf("开机自启动目前仅支持 Windows")
}
