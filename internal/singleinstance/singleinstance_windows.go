//go:build windows

package singleinstance

import (
	"fmt"

	"golang.org/x/sys/windows"
)

const mutexName = `Local\ACEManager.Desktop.SingleInstance.0F0D8B3A-8E9A-4E2D-9F3C-6B83F8A8D9A1`

// Acquire 创建一个由当前应用进程持有的命名 Mutex。
// Windows 会在最后一个句柄关闭（包括进程异常退出）时自动销毁它。
func Acquire() (bool, func(), error) {
	name, err := windows.UTF16PtrFromString(mutexName)
	if err != nil {
		return false, nil, fmt.Errorf("encode single-instance mutex name: %w", err)
	}
	handle, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		return false, nil, fmt.Errorf("create single-instance mutex: %w", err)
	}
	if err == windows.ERROR_ALREADY_EXISTS {
		_ = windows.CloseHandle(handle)
		return false, func() {}, nil
	}
	release := func() {
		_ = windows.CloseHandle(handle)
	}
	return true, release, nil
}
