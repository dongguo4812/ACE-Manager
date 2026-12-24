//go:build !windows

package perfmeasure

import "fmt"

func capturePlatform(pid uint32)(Sample,error){return Sample{},fmt.Errorf("当前平台不支持 Windows 进程性能采样")}

func readPriorityPlatform(pid uint32)(PriorityState,error){return PriorityState{},fmt.Errorf("当前平台不支持进程优先级读取")}
func setPriorityPlatform(pid uint32,creationTime100ns uint64,priorityClass uint32)error{return fmt.Errorf("当前平台不支持进程优先级修改")}

func ProcessExists(pid uint32, processName string) (bool, error) { return false, fmt.Errorf("当前平台不支持 Windows 进程枚举") }

func captureElevatedPlatform(pid uint32)(Sample,error){return Sample{},fmt.Errorf("当前平台不支持管理员进程性能采样")}
