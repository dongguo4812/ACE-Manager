//go:build windows

package elevation

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	seeMaskNoCloseProcess = 0x00000040
	swShowNormal          = 1
	waitObject0           = 0
	waitFailed            = 0xFFFFFFFF
)

type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIcon          uintptr
	hProcess       uintptr
}

var (
	shell32             = syscall.NewLazyDLL("shell32.dll")
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	procIsUserAnAdmin   = shell32.NewProc("IsUserAnAdmin")
	procShellExecuteExW = shell32.NewProc("ShellExecuteExW")
	procOpenProcess     = kernel32.NewProc("OpenProcess")
	procWaitForSingle   = kernel32.NewProc("WaitForSingleObject")
	procCloseHandle     = kernel32.NewProc("CloseHandle")
)

// Prepare 在需要时通过 UAC 启动提升后的同一程序。
// 未提升的父进程等待子进程，确保 Wails dev 能跟踪其生命周期。
func Prepare() (bool, error) {
	if parentPID := elevatedParentPID(); parentPID != 0 {
		admin, _, _ := procIsUserAnAdmin.Call()
		if admin == 0 {
			return true, fmt.Errorf("UAC 子进程未获得管理员权限")
		}
		// ShellExecuteExW 的 runas 启动可能不会保留 Wails CLI 注入的开发服务器环境变量。
		// 从父进程显式传递 URL，确保提升权限后的进程仍通过 Vite 提供前端页面。
		if devServerURL := elevatedDevServerURL(); devServerURL != "" {
			if err := os.Setenv("FRONTEND_DEVSERVER_URL", devServerURL); err != nil {
				return true, fmt.Errorf("恢复前端开发服务器地址失败：%w", err)
			}
		}
		go exitWhenParentStops(parentPID)
		return false, nil
	}

	admin, _, _ := procIsUserAnAdmin.Call()
	if admin != 0 {
		return false, nil
	}

	executable, err := os.Executable()
	if err != nil {
		return true, fmt.Errorf("获取程序路径失败：%w", err)
	}
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, err := syscall.UTF16PtrFromString(executable)
	if err != nil {
		return true, err
	}
	directory, err := syscall.UTF16PtrFromString(mustGetwd())
	if err != nil {
		return true, err
	}
	parameterText := fmt.Sprintf("--ace-elevated-parent=%d", os.Getpid())
	devServerURL := os.Getenv("FRONTEND_DEVSERVER_URL")
	if devServerURL == "" {
		if port := os.Getenv("WAILS_VITE_PORT"); port != "" {
			devServerURL = "http://localhost:" + port
		}
	}
	if devServerURL != "" {
		parameterText += " --ace-frontend-devserver-url=" + devServerURL
	}
	parameters, err := syscall.UTF16PtrFromString(parameterText)
	if err != nil {
		return true, err
	}

	info := shellExecuteInfo{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfo{})),
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verb,
		lpFile:       file,
		lpParameters: parameters,
		lpDirectory:  directory,
		nShow:        swShowNormal,
	}
	ok, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		if errno, isErrno := callErr.(syscall.Errno); isErrno && errno != 0 {
			return true, fmt.Errorf("请求 Windows UAC 提权失败：%w", errno)
		}
		return true, fmt.Errorf("请求 Windows UAC 提权失败")
	}
	if info.hProcess == 0 {
		return true, fmt.Errorf("Windows 未返回提升后进程句柄")
	}
	defer procCloseHandle.Call(info.hProcess)
	wait, _, waitErr := procWaitForSingle.Call(info.hProcess, 0xFFFFFFFF)
	if wait == waitFailed {
		return true, fmt.Errorf("等待管理员进程退出失败：%v", waitErr)
	}
	return true, nil
}

func elevatedParentPID() uint32 {
	const prefix = "--ace-elevated-parent="
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, prefix) {
			pid, _ := strconv.ParseUint(strings.TrimPrefix(arg, prefix), 10, 32)
			return uint32(pid)
		}
	}
	return 0
}

func elevatedDevServerURL() string {
	const prefix = "--ace-frontend-devserver-url="
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, prefix) {
			return strings.TrimPrefix(arg, prefix)
		}
	}
	return ""
}

func exitWhenParentStops(parentPID uint32) {
	const synchronize = 0x00100000
	handle, _, _ := procOpenProcess.Call(synchronize, 0, uintptr(parentPID))
	if handle == 0 {
		os.Exit(0)
	}
	defer procCloseHandle.Call(handle)
	result, _, _ := procWaitForSingle.Call(handle, 0xFFFFFFFF)
	if result == waitObject0 || result == waitFailed {
		os.Exit(0)
	}
}

func mustGetwd() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	return dir
}
