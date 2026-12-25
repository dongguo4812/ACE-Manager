//go:build !windows

package singleinstance

// Acquire 在非 Windows 平台不启用 Windows 桌面单实例限制。
func Acquire() (bool, func(), error) {
	return true, func() {}, nil
}
