//go:build windows

package autostart

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"golang.org/x/sys/windows/registry"
)

const autoStartRegistryPath = `Software\Microsoft\Windows\CurrentVersion\Run`
const autoStartRegistryValue = "ACE Manager"

func SetLaunchAtLogin(enabled bool) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, autoStartRegistryPath, registry.SET_VALUE)
	if err != nil {
		if !enabled && errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		key, _, err = registry.CreateKey(registry.CURRENT_USER, autoStartRegistryPath, registry.SET_VALUE)
		if err != nil {
			return fmt.Errorf("打开当前用户启动项失败: %w", err)
		}
	}
	defer key.Close()

	if !enabled {
		if err := key.DeleteValue(autoStartRegistryValue); err != nil && err != registry.ErrNotExist {
			return fmt.Errorf("删除开机启动项失败: %w", err)
		}
		return nil
	}

	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取程序路径失败: %w", err)
	}
	command := strconv.Quote(executable)
	if err := key.SetStringValue(autoStartRegistryValue, command); err != nil {
		return fmt.Errorf("写入当前用户开机启动项失败: %w", err)
	}
	return nil
}
