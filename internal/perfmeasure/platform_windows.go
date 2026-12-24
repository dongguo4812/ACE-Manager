//go:build windows

package perfmeasure

import (
 "fmt"
 "syscall"
 "time"
 "unsafe"
)

type filetime struct { Low uint32; High uint32 }
type ioCounters struct {
 ReadOperationCount uint64
 WriteOperationCount uint64
 OtherOperationCount uint64
 ReadTransferCount uint64
 WriteTransferCount uint64
 OtherTransferCount uint64
}

var (
 kernel32 = syscall.NewLazyDLL("kernel32.dll")
 procOpenProcess = kernel32.NewProc("OpenProcess")
 procCloseHandle = kernel32.NewProc("CloseHandle")
 procGetProcessTimes = kernel32.NewProc("GetProcessTimes")
 procGetProcessIoCounters = kernel32.NewProc("GetProcessIoCounters")
)

const processQueryLimitedInformation = 0x1000

func capturePlatform(pid uint32)(Sample,error){
 handle,_,callErr:=procOpenProcess.Call(processQueryLimitedInformation,0,uintptr(pid))
 if handle==0{return Sample{},fmt.Errorf("打开进程 %d 失败（只读查询权限）: %w",pid,callErr)}
 defer procCloseHandle.Call(handle)
 var creation,exit,kernel,user filetime
 ok,_,callErr:=procGetProcessTimes.Call(handle,uintptr(unsafe.Pointer(&creation)),uintptr(unsafe.Pointer(&exit)),uintptr(unsafe.Pointer(&kernel)),uintptr(unsafe.Pointer(&user)))
 if ok==0{return Sample{},fmt.Errorf("读取进程 %d CPU 时间失败: %w",pid,callErr)}
 var counters ioCounters
 ok,_,callErr=procGetProcessIoCounters.Call(handle,uintptr(unsafe.Pointer(&counters)))
 if ok==0{return Sample{},fmt.Errorf("读取进程 %d I/O 计数失败: %w",pid,callErr)}
 cpu:=filetimeValue(kernel)+filetimeValue(user)
 return Sample{PID:pid,CapturedAt:time.Now(),CreationTime100ns:filetimeValue(creation),CPUTime100ns:cpu,ReadBytes:counters.ReadTransferCount,WriteBytes:counters.WriteTransferCount,ReadOperations:counters.ReadOperationCount,WriteOperations:counters.WriteOperationCount},nil
}

func filetimeValue(value filetime)uint64{return uint64(value.High)<<32|uint64(value.Low)}
