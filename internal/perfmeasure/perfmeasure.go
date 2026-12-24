package perfmeasure

import (
 "fmt"
 "time"
)

type Sample struct {
 PID uint32 `json:"pid"`
 CapturedAt time.Time `json:"capturedAt"`
 CreationTime100ns uint64 `json:"creationTime100ns"`
 CPUTime100ns uint64 `json:"cpuTime100ns"`
 ReadBytes uint64 `json:"readBytes"`
 WriteBytes uint64 `json:"writeBytes"`
 ReadOperations uint64 `json:"readOperations"`
 WriteOperations uint64 `json:"writeOperations"`
 AffinityMask uint64 `json:"affinityMask"`
 SystemAffinityMask uint64 `json:"systemAffinityMask"`
 AffinityAvailable bool `json:"affinityAvailable"`
 IOAvailable bool `json:"ioAvailable"`
 IOError string `json:"ioError"`
}

type Delta struct {
 Elapsed time.Duration `json:"elapsed"`
 CPUPercent float64 `json:"cpuPercent"`
 ReadBytesPerSecond float64 `json:"readBytesPerSecond"`
 WriteBytesPerSecond float64 `json:"writeBytesPerSecond"`
 ReadOperationsPerSecond float64 `json:"readOperationsPerSecond"`
 WriteOperationsPerSecond float64 `json:"writeOperationsPerSecond"`
 IOAvailable bool `json:"ioAvailable"`
 IOError string `json:"ioError"`
}

func Capture(pid uint32)(Sample,error){return capturePlatform(pid)}

// CaptureElevated uses process-query access available to the administrator helper.
func CaptureElevated(pid uint32)(Sample,error){return captureElevatedPlatform(pid)}

func ioError(before,after Sample)string{if !after.IOAvailable{return after.IOError};if !before.IOAvailable{return before.IOError};return ""}
func ioRate(after,before uint64,seconds float64,available bool)float64{if !available{return 0};return float64(after-before)/seconds}

func Compare(before,after Sample)(Delta,error){
 if before.PID==0||before.PID!=after.PID{return Delta{},fmt.Errorf("性能样本 PID 不匹配")}
 if before.CreationTime100ns!=0&&after.CreationTime100ns!=0&&before.CreationTime100ns!=after.CreationTime100ns{return Delta{},fmt.Errorf("PID 已被其他进程复用，拒绝比较性能计数器")}
 elapsed:=after.CapturedAt.Sub(before.CapturedAt)
 if elapsed<=0{return Delta{},fmt.Errorf("性能样本时间间隔无效")}
 if after.CPUTime100ns<before.CPUTime100ns||after.ReadBytes<before.ReadBytes||after.WriteBytes<before.WriteBytes||after.ReadOperations<before.ReadOperations||after.WriteOperations<before.WriteOperations{return Delta{},fmt.Errorf("进程性能计数器发生回退，可能进程已重启或 PID 已复用")}
 seconds:=elapsed.Seconds()
 return Delta{
  Elapsed:elapsed,
  CPUPercent:float64(after.CPUTime100ns-before.CPUTime100ns)*10000/float64(elapsed.Nanoseconds()),
  IOAvailable:before.IOAvailable&&after.IOAvailable,
  IOError:ioError(before,after),
  ReadBytesPerSecond:ioRate(after.ReadBytes,before.ReadBytes,seconds,before.IOAvailable&&after.IOAvailable),
  WriteBytesPerSecond:ioRate(after.WriteBytes,before.WriteBytes,seconds,before.IOAvailable&&after.IOAvailable),
  ReadOperationsPerSecond:ioRate(after.ReadOperations,before.ReadOperations,seconds,before.IOAvailable&&after.IOAvailable),
  WriteOperationsPerSecond:ioRate(after.WriteOperations,before.WriteOperations,seconds,before.IOAvailable&&after.IOAvailable),
 },nil
}

const (
 PriorityIdle uint32 = 0x00000040
 PriorityNormal uint32 = 0x00000020
 PriorityHigh uint32 = 0x00000080
 PriorityRealtime uint32 = 0x00000100
 PriorityAboveNormal uint32 = 0x00008000
 PriorityBelowNormal uint32 = 0x00004000
)

type PriorityState struct {
 PID uint32
 CreationTime100ns uint64
 ExecutablePath string
 PriorityClass uint32
}

func ReadPriority(pid uint32)(PriorityState,error){return readPriorityPlatform(pid)}
func SetPriorityClass(pid uint32,creationTime100ns uint64,priorityClass uint32)error{return setPriorityPlatform(pid,creationTime100ns,priorityClass)}
