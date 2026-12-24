//go:build !windows

package perfmeasure

import "fmt"

func capturePlatform(pid uint32)(Sample,error){return Sample{},fmt.Errorf("当前平台不支持 Windows 进程性能采样")}
