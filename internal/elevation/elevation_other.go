//go:build !windows

package elevation

import (
	"context"
	"fmt"

	"github.com/dongguo4812/ACE-Manager/internal/priority"
	"github.com/dongguo4812/ACE-Manager/internal/processwatch"
)

func IsHelperMode() bool { return false }
func RunHelperMode() error { return nil }
func StartProcessMonitor(context.Context, func(processwatch.Event), func(error)) (func(), error) {
	return nil, fmt.Errorf("当前平台不支持管理员 WMI 辅助进程")
}
func ReadPriority(uint32) (priority.PriorityState, error) {
	return priority.PriorityState{}, fmt.Errorf("当前平台不支持管理员进程优先级读取")
}
func RestorePriorityClass(uint32, uint64, uint32) error {
	return fmt.Errorf("当前平台不支持管理员进程优先级恢复")
}
func ReadPriorityIfConnected(uint32) (priority.PriorityState, error) {
	return priority.PriorityState{}, fmt.Errorf("当前平台不支持管理员进程优先级读取")
}
func SetPriorityClass(uint32, uint64, uint32) error {
	return fmt.Errorf("当前平台不支持管理员进程优先级操作")
}
func IsConnected() bool { return false }
func Close() {}

func TerminateProcess(uint32, string, uint64) error { return fmt.Errorf("当前平台不支持管理员进程结束") }
func IsProcessRunning(uint32, string, uint64) (bool, error) { return false, fmt.Errorf("当前平台不支持管理员进程状态检查") }
