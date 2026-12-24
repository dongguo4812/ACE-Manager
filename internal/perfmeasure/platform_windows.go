//go:build windows

package perfmeasure

import (
 "fmt"
 "strings"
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
 procGetProcessAffinityMask = kernel32.NewProc("GetProcessAffinityMask")
 procGetPriorityClass = kernel32.NewProc("GetPriorityClass")
 procSetPriorityClass = kernel32.NewProc("SetPriorityClass")
 procQueryFullProcessImageName = kernel32.NewProc("QueryFullProcessImageNameW")
)

const (
 processQueryInformation = 0x0400
 processQueryLimitedInformation = 0x1000
 processSetInformation = 0x0200
 processSynchronize = 0x00100000

 // Match the access mask used by SGuardTuner for SGuard process tuning:
 // PROCESS_QUERY_INFORMATION | PROCESS_SET_INFORMATION | SYNCHRONIZE.
 // Reference: https://github.com/vcveg/SGuardTuner/blob/main/SGuardTuner.cs
 processPriorityAccess = processQueryInformation | processSetInformation | processSynchronize
)

func capturePlatform(pid uint32)(Sample,error){return captureWithAccess(pid,processQueryLimitedInformation)}

func captureElevatedPlatform(pid uint32)(Sample,error){return captureWithAccess(pid,processQueryInformation)}

func captureWithAccess(pid uint32,access uint32)(Sample,error){
 handle,_,callErr:=procOpenProcess.Call(uintptr(access),0,uintptr(pid))
 if handle==0{return Sample{},fmt.Errorf("打开进程 %d 失败（只读查询权限）: %w",pid,callErr)}
 defer procCloseHandle.Call(handle)
 var creation,exit,kernel,user filetime
 ok,_,callErr:=procGetProcessTimes.Call(handle,uintptr(unsafe.Pointer(&creation)),uintptr(unsafe.Pointer(&exit)),uintptr(unsafe.Pointer(&kernel)),uintptr(unsafe.Pointer(&user)))
 if ok==0{return Sample{},fmt.Errorf("读取进程 %d CPU 时间失败: %w",pid,callErr)}
 var counters ioCounters
 ioOK,_,ioErr:=procGetProcessIoCounters.Call(handle,uintptr(unsafe.Pointer(&counters)))
 cpu:=filetimeValue(kernel)+filetimeValue(user)
 var processMask,systemMask uintptr
 affinityOK,_,_:=procGetProcessAffinityMask.Call(handle,uintptr(unsafe.Pointer(&processMask)),uintptr(unsafe.Pointer(&systemMask)))
 sample:=Sample{PID:pid,CapturedAt:time.Now(),CreationTime100ns:filetimeValue(creation),CPUTime100ns:cpu,AffinityMask:uint64(processMask),SystemAffinityMask:uint64(systemMask),AffinityAvailable:affinityOK!=0,IOAvailable:ioOK!=0}
 if ioOK!=0{sample.ReadBytes=counters.ReadTransferCount;sample.WriteBytes=counters.WriteTransferCount;sample.ReadOperations=counters.ReadOperationCount;sample.WriteOperations=counters.WriteOperationCount}else{sample.IOError=fmt.Sprintf("读取进程 %d I/O 计数失败（PROCESS_QUERY_INFORMATION 权限不足）: %v",pid,ioErr)}
 return sample,nil
}


var (
 procCreateToolhelp32Snapshot = kernel32.NewProc("CreateToolhelp32Snapshot")
 procProcess32FirstW = kernel32.NewProc("Process32FirstW")
 procProcess32NextW = kernel32.NewProc("Process32NextW")
)

type processEntry32W struct {
 Size uint32
 Usage uint32
 ProcessID uint32
 DefaultHeapID uintptr
 ModuleID uint32
 Threads uint32
 ParentProcessID uint32
 BasePriority int32
 Flags uint32
 ExeFile [260]uint16
}

// ProcessExists 通过系统进程快照确认 PID 和映像名是否仍匹配。
// 不打开目标进程句柄，因此不会把受保护进程的 Access Denied 误判为进程退出。
func ProcessExists(pid uint32, processName string) (bool, error) {
 snapshot, _, callErr := procCreateToolhelp32Snapshot.Call(0x00000002, 0)
 if snapshot == ^uintptr(0) { return false, fmt.Errorf("枚举系统进程失败: %w", callErr) }
 defer procCloseHandle.Call(snapshot)
 entry := processEntry32W{Size:uint32(unsafe.Sizeof(processEntry32W{}))}
 ok, _, callErr := procProcess32FirstW.Call(snapshot, uintptr(unsafe.Pointer(&entry)))
 if ok == 0 { return false, fmt.Errorf("读取系统进程快照失败: %w", callErr) }
 for {
  if entry.ProcessID == pid && strings.EqualFold(syscall.UTF16ToString(entry.ExeFile[:]), processName) { return true, nil }
  entry = processEntry32W{Size:uint32(unsafe.Sizeof(processEntry32W{}))}
  ok, _, _ = procProcess32NextW.Call(snapshot, uintptr(unsafe.Pointer(&entry)))
  if ok == 0 { break }
 }
 return false, nil
}

func filetimeValue(value filetime)uint64{return uint64(value.High)<<32|uint64(value.Low)}

func readPriorityPlatform(pid uint32)(PriorityState,error){
 handle,_,callErr:=procOpenProcess.Call(processQueryLimitedInformation,0,uintptr(pid))
 if handle==0{return PriorityState{},fmt.Errorf("打开进程 %d 读取优先级失败（PROCESS_QUERY_LIMITED_INFORMATION）: %w",pid,callErr)}
 defer procCloseHandle.Call(handle)
 priority,_,callErr:=procGetPriorityClass.Call(handle)
 if priority==0{return PriorityState{},fmt.Errorf("读取进程 %d 优先级失败: %w",pid,callErr)}
 var creation,exit,kernel,user filetime
 ok,_,callErr:=procGetProcessTimes.Call(handle,uintptr(unsafe.Pointer(&creation)),uintptr(unsafe.Pointer(&exit)),uintptr(unsafe.Pointer(&kernel)),uintptr(unsafe.Pointer(&user)))
 if ok==0{return PriorityState{},fmt.Errorf("读取进程 %d 创建时间失败: %w",pid,callErr)}
 var pathBuffer [32768]uint16
 pathLength:=uint32(len(pathBuffer))
 pathOK,_,_:=procQueryFullProcessImageName.Call(handle,0,uintptr(unsafe.Pointer(&pathBuffer[0])),uintptr(unsafe.Pointer(&pathLength)))
 imagePath:=""
 if pathOK!=0{imagePath=syscall.UTF16ToString(pathBuffer[:pathLength])}
 return PriorityState{PID:pid,CreationTime100ns:filetimeValue(creation),ExecutablePath:imagePath,PriorityClass:uint32(priority)},nil
}

func setPriorityPlatform(pid uint32,creationTime100ns uint64,priorityClass uint32)error{
 handle,_,callErr:=procOpenProcess.Call(processPriorityAccess,0,uintptr(pid))
 if handle==0{return fmt.Errorf("打开进程 %d 修改优先级失败（PROCESS_QUERY_INFORMATION | PROCESS_SET_INFORMATION | SYNCHRONIZE，与 SGuardTuner 一致）: %w",pid,callErr)}
 defer procCloseHandle.Call(handle)
 var creation,exit,kernel,user filetime
 ok,_,callErr:=procGetProcessTimes.Call(handle,uintptr(unsafe.Pointer(&creation)),uintptr(unsafe.Pointer(&exit)),uintptr(unsafe.Pointer(&kernel)),uintptr(unsafe.Pointer(&user)))
 if ok==0{return fmt.Errorf("读取进程 %d 创建时间失败: %w",pid,callErr)}
 if filetimeValue(creation)!=creationTime100ns{return fmt.Errorf("PID %d 已被其他进程复用，拒绝修改优先级",pid)}
 ok,_,callErr=procSetPriorityClass.Call(handle,uintptr(priorityClass))
 if ok==0{return fmt.Errorf("设置进程 %d 优先级失败: %w",pid,callErr)}
 return nil
}
