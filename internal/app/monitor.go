package app

import (
 "context"
 "fmt"
	"path/filepath"
 "strings"
 "time"
 "github.com/dongguo4812/ACE-Manager/internal/elevation"
 "github.com/dongguo4812/ACE-Manager/internal/processwatch"
)

const maxMonitorEvents = 200

// appendRecentMonitorEvent 保留最近的有限数量事件，避免监控历史无限增长。
func appendRecentMonitorEvent(status *ProcessMonitorStatus, event processwatch.Event) {
 status.Events = append(status.Events, event)
 if len(status.Events) > maxMonitorEvents {
  status.Events = append([]processwatch.Event(nil), status.Events[len(status.Events)-maxMonitorEvents:]...)
 }
}

// StartProcessMonitor 启动 Windows WMI 进程生命周期观察。
func(s *Service)StartProcessMonitor()error{
 s.monitorMu.Lock()
 if s.processMonitor!=nil{s.monitorMu.Unlock();return fmt.Errorf("进程监控已经启动")}
 s.monitorStatus=ProcessMonitorStatus{State:"starting",StartedAt:time.Now().UTC().Format(time.RFC3339Nano),Events:[]processwatch.Event{},ActiveProcesses:[]processwatch.Event{}}
 s.monitorMu.Unlock()
 monitor,err:=elevation.StartProcessMonitor(context.Background(),func(event processwatch.Event){
  if event.Type=="diagnostic"{if event.ProcessName=="ACE-AutoStart"{if strings.Contains(event.Detail,"失败")||strings.Contains(event.Detail,"无法定位"){s.logger.Warn("游戏盘 ACE 自动启动异常","detail",event.Detail)}else{s.logger.Info("游戏盘 ACE 自动启动状态","detail",event.Detail)}}else{s.logger.Warn("进程监控诊断信息","detail",event.Detail)};return}
  if event.Type=="ready"{
  s.monitorMu.Lock();s.monitorStatus.State="running";s.monitorMu.Unlock()
  s.logger.Info("WMI 进程监听订阅已就绪","listener_pid",event.ProcessID)
  return
  }
  s.monitorMu.Lock()
  s.monitorStatus.Events=append(s.monitorStatus.Events,event)
  appendRecentMonitorEvent(&s.monitorStatus, event)
  applyProcessEvent(&s.monitorStatus,event)
  s.monitorMu.Unlock()
  if event.Type=="stop" {
   if strings.EqualFold(event.ProcessName,"SGuard64.exe") { s.cleanupExitedPriorityRecord(event) }
  } else if (event.Type=="start"||event.Type=="snapshot") && strings.EqualFold(event.ProcessName,"SGuard64.exe") && strings.TrimSpace(event.ExecutablePath)!="" {
   go s.applyPersistedPriorityPolicy(event)
  }
  s.logger.Info("捕获进程生命周期事件","event_type",event.Type,"process_name",event.ProcessName,"pid",event.ProcessID,"parent_pid",event.ParentProcessID,"path",event.ExecutablePath,"timestamp",event.Timestamp)
 },func(watchErr error){
  s.monitorMu.Lock();s.monitorStatus.Error=watchErr.Error();s.monitorStatus.State="error";s.monitorMu.Unlock()
  s.logger.Error("进程监听器异常","error",watchErr)
 })
 if err!=nil{s.monitorMu.Lock();s.monitorStatus.State="error";s.monitorStatus.Error=err.Error();s.monitorMu.Unlock();s.logger.Error("启动进程监控失败","error",err);return err}
 s.monitorMu.Lock();s.processMonitor=monitor;s.monitorMu.Unlock()
 s.logger.Info("进程生命周期监控已启动","mechanism","WMI Win32_ProcessStartTrace/StopTrace")
 return nil
}

// GetProcessMonitorStatus 返回监听状态和最近的进程事件。
func(s *Service)GetProcessMonitorStatus()ProcessMonitorStatus{
 s.monitorMu.RLock();defer s.monitorMu.RUnlock()
 status:=s.monitorStatus
 status.Events=append([]processwatch.Event(nil),s.monitorStatus.Events...)
 status.ActiveProcesses=append([]processwatch.Event(nil),s.monitorStatus.ActiveProcesses...)
 return status
}

// StopProcessMonitor 停止监听并等待隐藏的 PowerShell 订阅进程退出。
func(s *Service)StopProcessMonitor()error{
 s.monitorMu.Lock();monitor:=s.processMonitor
 if monitor==nil{s.monitorStatus.State="stopped";s.monitorStatus.ActiveProcesses=[]processwatch.Event{};s.monitorMu.Unlock();return nil}
 s.monitorStatus.State="stopping";s.monitorMu.Unlock()
 monitor()
 s.monitorMu.Lock();s.processMonitor=nil;s.monitorStatus.State="stopped";s.monitorStatus.ActiveProcesses=[]processwatch.Event{};s.monitorMu.Unlock()
 s.logger.Info("进程生命周期监控已停止")
 return nil
}

// Close 在桌面应用退出时停止所有后台任务。
func(s *Service)Close(){
 s.mu.Lock();for _,task:=range s.scans{task.cancel()};s.mu.Unlock()
 if err:=s.StopProcessMonitor();err!=nil{s.logger.Error("关闭进程监控失败","error",err)}
 s.logger.Info("保留已保存的 ACE 进程优先级策略；应用退出时不会恢复系统优先级")
 elevation.Close()
 s.logger.Info("应用后台任务已清理")
}


// applyProcessEvent 以 PID 和进程名关联快照、启动与退出事件，避免退出事件误删已复用 PID 的其他进程。
func applyProcessEvent(status *ProcessMonitorStatus,event processwatch.Event){
 switch event.Type {
 case "start","snapshot":
  for i,active:=range status.ActiveProcesses {
   if active.ProcessID==event.ProcessID { status.ActiveProcesses[i]=event; return }
  }
  status.ActiveProcesses=append(status.ActiveProcesses,event)
 case "stop":
  for i:=len(status.ActiveProcesses)-1;i>=0;i-- {
   active:=status.ActiveProcesses[i]
   if active.ProcessID==event.ProcessID && strings.EqualFold(active.ProcessName,event.ProcessName) {
    activeAt,activeErr:=time.Parse(time.RFC3339Nano,active.Timestamp)
    stopAt,stopErr:=time.Parse(time.RFC3339Nano,event.Timestamp)
    if activeErr==nil&&stopErr==nil&&stopAt.Before(activeAt){return}
    status.ActiveProcesses=append(status.ActiveProcesses[:i],status.ActiveProcesses[i+1:]...)
    return
   }
  }
 }
}


// cleanupExitedPriorityRecord 清理已退出进程的持久化优先级恢复记录，不触发 UAC。
func(s *Service)cleanupExitedPriorityRecord(event processwatch.Event){
 stoppedAt,err:=time.Parse(time.RFC3339Nano,event.Timestamp)
 if err!=nil{return}
 s.monitorMu.RLock()
 for _,active:=range s.monitorStatus.ActiveProcesses{
  if active.ProcessID==event.ProcessID&&strings.EqualFold(active.ProcessName,event.ProcessName){
   activeAt,parseErr:=time.Parse(time.RFC3339Nano,active.Timestamp)
   if parseErr==nil&&activeAt.After(stoppedAt){s.monitorMu.RUnlock();return}
  }
 }
 s.monitorMu.RUnlock()
 s.priorityMu.Lock()
 defer s.priorityMu.Unlock()
 record,ok:=s.priorityRestore[event.ProcessID]
 if !ok||!strings.EqualFold(record.ProcessName,event.ProcessName){return}
 appliedAt,err:=time.Parse(time.RFC3339Nano,record.AppliedAt)
 if err!=nil||stoppedAt.Before(appliedAt){return}
 delete(s.priorityRestore,event.ProcessID)
 if err=s.persistPriorityRecordsLocked();err!=nil{
  s.priorityRestore[event.ProcessID]=record
  s.logger.Error("清理已退出进程的优先级恢复记录失败","pid",event.ProcessID,"error",err)
  return
 }
 s.logger.Info("已清理退出进程的优先级恢复记录","pid",event.ProcessID,"process_name",event.ProcessName)
}

type ACEProcessPriority struct {
 ProcessName string `json:"processName"`
 ProcessID uint32 `json:"processId"`
 PriorityClass uint32 `json:"priorityClass"`
 PriorityManaged bool `json:"priorityManaged"`
 Error string `json:"error"`
}

func(s *Service)removeConfirmedExitedProcess(target processwatch.Event) {
 s.monitorMu.Lock()
 found := false
 for _, active := range s.monitorStatus.ActiveProcesses {
  if active.ProcessID == target.ProcessID && strings.EqualFold(active.ProcessName, target.ProcessName) {
   activeAt, activeErr := time.Parse(time.RFC3339Nano, active.Timestamp)
   targetAt, targetErr := time.Parse(time.RFC3339Nano, target.Timestamp)
   if activeErr == nil && targetErr == nil && activeAt.After(targetAt) { s.monitorMu.Unlock(); return }
   found = true
   break
  }
 }
 if found {
  stopped := target
  stopped.Type = "stop"
  stopped.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
  applyProcessEvent(&s.monitorStatus, stopped)
  s.monitorStatus.Events = append(s.monitorStatus.Events, stopped)
  appendRecentMonitorEvent(&s.monitorStatus, stopped)
 }
 s.monitorMu.Unlock()
 if found { s.cleanupExitedPriorityRecord(processwatch.Event{Type:"stop", ProcessID:target.ProcessID, ProcessName:target.ProcessName, Timestamp:time.Now().UTC().Format(time.RFC3339Nano)}) }
}

// GetACEProcessPriorities returns only current ACE process priority states; it does not collect performance data.
func(s *Service)GetACEProcessPriorities()([]ACEProcessPriority,error){
 s.monitorMu.RLock()
 if s.monitorStatus.State!="running" { s.monitorMu.RUnlock(); return nil,fmt.Errorf("请先启动进程监控") }
 active:=append([]processwatch.Event(nil),s.monitorStatus.ActiveProcesses...)
 s.monitorMu.RUnlock()
 results:=make([]ACEProcessPriority,0,2)
 seen:=map[uint32]bool{}
 for _,event:=range active {
  name:=strings.ToLower(event.ProcessName)
  if (name!="sguard64.exe"&&name!="sguardsvc64.exe")||seen[event.ProcessID] { continue }
  seen[event.ProcessID]=true
  item:=ACEProcessPriority{ProcessName:event.ProcessName,ProcessID:event.ProcessID}
  state,err:=elevation.ReadPriority(event.ProcessID)
  if err!=nil { item.Error=err.Error() } else if event.ExecutablePath!=""&&state.ExecutablePath!=""&&!strings.EqualFold(filepath.Clean(event.ExecutablePath),filepath.Clean(state.ExecutablePath)) {
   item.Error="进程实际映像路径与监控记录不一致，已忽略优先级状态"
  } else {
   item.PriorityClass=state.PriorityClass
   s.priorityMu.Lock()
   record,managed:=s.priorityRestore[event.ProcessID]
   item.PriorityManaged=managed&&record.CreationTime100ns==state.CreationTime100ns&&record.AppliedPriority==state.PriorityClass
   s.priorityMu.Unlock()
  }
  results=append(results,item)
 }
 return results,nil
}

