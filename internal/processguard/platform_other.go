//go:build !windows

package processguard

import (
	"context"
	"fmt"
)

func Scan() ([]Process,error) { return nil,fmt.Errorf("进程扫描目前仅支持 Windows") }
func ScanMatchingNames([]string) ([]Process,error) { return nil,fmt.Errorf("进程扫描目前仅支持 Windows") }
func Watch(context.Context,[]Rule,func(Process)) error { return fmt.Errorf("WMI 进程启动监听目前仅支持 Windows") }
func Terminate(Process) error { return fmt.Errorf("结束进程目前仅支持 Windows") }
