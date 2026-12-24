//go:build !windows

package elevation

import (
	"context"
	"fmt"

	"github.com/dongguo4812/ACE-Manager/internal/perfmeasure"
	"github.com/dongguo4812/ACE-Manager/internal/processwatch"
)

func IsHelperMode() bool { return false }
func RunHelperMode() error { return nil }
func StartProcessMonitor(context.Context, func(processwatch.Event), func(error)) (func(), error) {
	return nil, fmt.Errorf("当前平台不支持管理员 WMI 辅助进程")
}
func CapturePerformance(uint32) (perfmeasure.Sample, error) { return perfmeasure.Sample{}, fmt.Errorf("当前平台不支持管理员进程性能采样") }
func ReadPriority(uint32) (perfmeasure.PriorityState, error) {
	return perfmeasure.PriorityState{}, fmt.Errorf("当前平台不支持管理员进程优先级读取")
}
func RestorePriorityClass(uint32, uint64, uint32) error {
	return fmt.Errorf("当前平台不支持管理员进程优先级恢复")
}
func ReadPriorityIfConnected(uint32) (perfmeasure.PriorityState, error) {
	return perfmeasure.PriorityState{}, fmt.Errorf("当前平台不支持管理员进程优先级读取")
}
func SetPriorityClass(uint32, uint64, uint32) error {
	return fmt.Errorf("当前平台不支持管理员进程优先级操作")
}
func IsConnected() bool { return false }
func Close() {}
