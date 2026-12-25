//go:build !windows

package perfmeasure

import "fmt"

func readPriorityPlatform(pid uint32)(PriorityState,error){return PriorityState{},fmt.Errorf("当前平台不支持进程优先级读取")}
func setPriorityPlatform(pid uint32,creationTime100ns uint64,priorityClass uint32)error{return fmt.Errorf("当前平台不支持进程优先级修改")}
