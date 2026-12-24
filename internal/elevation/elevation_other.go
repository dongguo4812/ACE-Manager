//go:build !windows

package elevation

// Prepare 在非 Windows 平台不执行提权。
func Prepare() (bool, error) { return false, nil }
