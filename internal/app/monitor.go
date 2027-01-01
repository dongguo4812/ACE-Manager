package app

import (
 "context"
 "fmt"
	"path/filepath"
 "strings"
 "time"
 "github.com/dongguo4812/ACE-Manager/internal/elevation"
 "github.com/dongguo4812/ACE-Manager/internal/processwatch"
	"github.com/dongguo4812/ACE-Manager/internal/priority"
)

const maxMonitorEvents = 200

// appendRecentMonitorEvent 保留最近的有限数量事件，避免监控历史无限增长。
func appendRecentMonitorEvent(status *ProcessMonitorStatus, event processwatch.Event) {
 status.Events = append(status.Events, event)
 if len(status.Events) > maxMonitorEvents {
  status.Events = append([]processwatch.Event(nil), status.Events[len(status.Events)-maxMonitorEvents:]...)
 }
}

// appendMonitorEventLocked records an event and assigns its monotonically increasing sequence.
// The caller must hold monitorMu.
func (s *Service) appendMonitorEventLocked(event processwatch.Event) ProcessMonitorUpdate {
	s.monitorStatus.Sequence++
	appendRecentMonitorEvent(&s.monitorStatus, event)
	copyOfEvent := event
	return ProcessMonitorUpdate{Sequence: s.monitorStatus.Sequence, Event: &copyOfEvent}
}

// emitMonitorUpdate publishes an update after monitorMu has been released.
func (s *Service) emitMonitorUpdate(update ProcessMonitorUpdate) {
	s.monitorMu.RLock()
	emitter := s.monitorEventEmitter
	s.monitorMu.RUnlock()
	if emitter != nil {
		emitter(update)
	}
}

// emitMonitorState publishes lifecycle changes that do not represent process events.
func (s *Service) emitMonitorState(state, message string) {
	s.monitorMu.RLock()
	emitter := s.monitorEventEmitter
	s.monitorMu.RUnlock()
	if emitter != nil {
		emitter(ProcessMonitorUpdate{State: state, Error: message})
	}
}

// appendPriorityHistoryEvent 将自动优先级变更写入进程监控事件历史。
func (s *Service) appendPriorityHistoryEvent(pid uint32, processName, detail string) {
 event := processwatch.Event{
  Type: "priority",
  ProcessName: processName,
  ProcessID: pid,
  Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
  Detail: detail,
 }
 s.monitorMu.Lock()
 update := s.appendMonitorEventLocked(event)
 s.monitorMu.Unlock()
 s.emitMonitorUpdate(update)
}

// StartProcessMonitor 启动 Windows WMI 进程生命周期观察。
func(s *Service)StartProcessMonitor()error{
 s.monitorMu.Lock()
 if s.processMonitor!=nil{s.monitorMu.Unlock();return fmt.Errorf("进程监控已经启动")}
 sequence:=s.monitorStatus.Sequence
 s.monitorStatus=ProcessMonitorStatus{State:"starting",StartedAt:time.Now().UTC().Format(time.RFC3339Nano),Sequence:sequence,Events:[]processwatch.Event{},ActiveProcesses:[]processwatch.Event{}}
 s.monitorMu.Unlock()
 monitor,err:=elevation.StartProcessMonitor(context.Background(),func(event processwatch.Event){
  if event.Type=="diagnostic"{if event.ProcessName=="ACE-AutoStart"{if strings.Contains(event.Detail,"失败")||strings.Contains(event.Detail,"无法定位"){s.logger.Warn("游戏盘 ACE 自动启动异常","detail",event.Detail)}else{s.logger.Info("游戏盘 ACE 自动启动状态","detail",event.Detail)}}else{s.logger.Warn("进程监控诊断信息","detail",event.Detail)};return}
  if event.Type=="ready"{
  s.monitorMu.Lock();s.monitorStatus.State="running";s.monitorMu.Unlock()
  s.emitMonitorState("running", "")
  s.logger.Info("WMI 进程监听订阅已就绪","listener_pid",event.ProcessID)
  return
  }
  s.monitorMu.Lock()
  update := s.appendMonitorEventLocked(event)
  applyProcessEvent(&s.monitorStatus,event)
  s.monitorMu.Unlock()
  s.emitMonitorUpdate(update)
  if event.Type=="stop" {
   if strings.EqualFold(event.ProcessName,"SGuard64.exe") { s.cleanupExitedPriorityRecord(event) }
  } else if (event.Type=="start"||event.Type=="snapshot") && strings.EqualFold(event.ProcessName,"SGuard64.exe") && strings.TrimSpace(event.ExecutablePath)!="" {
   go s.applyPersistedPriorityPolicy(event)
  }
  if (event.Type=="start"||event.Type=="snapshot"||event.Type=="stop") && isTFTPriorityTriggerProcess(event.ProcessName) {
   s.syncTFTClientPriority()
  }
  s.logger.Debug("捕获进程生命周期事件","event_type",event.Type,"process_name",event.ProcessName,"pid",event.ProcessID,"parent_pid",event.ParentProcessID,"path",event.ExecutablePath,"timestamp",event.Timestamp)
 },func(watchErr error){
  s.monitorMu.Lock();s.monitorStatus.Error=watchErr.Error();s.monitorStatus.State="error";s.monitorMu.Unlock()
  s.emitMonitorState("error", watchErr.Error())
  s.logger.Error("进程监听器异常","error",watchErr)
  s.restoreTFTClientPriorities()
 })
 if err!=nil{s.monitorMu.Lock();s.monitorStatus.State="error";s.monitorStatus.Error=err.Error();s.monitorMu.Unlock();s.emitMonitorState("error", err.Error());s.logger.Error("启动进程监控失败","error",err);return err}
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

// StopProcessMonitor 停止 WMI 事件订阅并等待原生监听线程退出。
func(s *Service)StopProcessMonitor()error{
 s.monitorMu.Lock();monitor:=s.processMonitor
 if monitor==nil{s.monitorStatus.State="stopped";s.monitorMu.Unlock();s.restoreTFTClientPriorities();s.monitorMu.Lock();s.monitorStatus.ActiveProcesses=[]processwatch.Event{};s.monitorMu.Unlock();s.emitMonitorState("stopped", "");return nil}
 s.monitorStatus.State="stopping";s.monitorMu.Unlock()
 monitor()
 s.restoreTFTClientPriorities()
 s.monitorMu.Lock();s.processMonitor=nil;s.monitorStatus.State="stopped";s.monitorStatus.ActiveProcesses=[]processwatch.Event{};s.monitorMu.Unlock()
 s.emitMonitorState("stopped", "")
 s.logger.Info("进程生命周期监控已停止")
 return nil
}

// Close 在桌面应用退出时停止所有后台任务。
func(s *Service)Close(){
 s.guardMu.Lock(); s.guard.Stop(); s.guardStatus.Watching=false; _ = s.persistProcessGuardLocked(); s.guardMu.Unlock()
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


func priorityLabel(value uint32) string {
 switch value {
 case priority.PriorityIdle: return "低（IDLE）"
 case priority.PriorityBelowNormal: return "低于正常（Below Normal）"
 case priority.PriorityNormal: return "正常（Normal）"
 case priority.PriorityAboveNormal: return "高于正常（Above Normal）"
 case priority.PriorityHigh: return "高（High）"
 case priority.PriorityRealtime: return "实时（Realtime）"
 default: return fmt.Sprintf("未知（0x%X）", value)
 }
}

func isTFTPriorityTriggerProcess(name string) bool {
 switch strings.ToLower(strings.TrimSpace(name)) {
 case "tfttencentclient-win64-shipping.exe", "tfttencentclient.exe", "league of legends.exe", "leagueclient.exe":
  return true
 default:
  return false
 }
}

// syncTFTClientPriority 在任一指定的 TFT 或 LOL 游戏进程运行期间降低 LOL 客户端优先级。
func (s *Service) syncTFTClientPriority() {
 s.monitorMu.RLock()
 active := append([]processwatch.Event(nil), s.monitorStatus.ActiveProcesses...)
 s.monitorMu.RUnlock()

 tftRunning := false
 clients := make(map[uint32]processwatch.Event)
 for _, event := range active {
  if strings.EqualFold(event.ProcessName, "TFTTencentClient-Win64-Shipping.exe") ||
   strings.EqualFold(event.ProcessName, "TFTTencentClient.exe") ||
   strings.EqualFold(event.ProcessName, "League of Legends.exe") {
   tftRunning = true
  }
  if strings.EqualFold(event.ProcessName, "LeagueClient.exe") && event.ProcessID != 0 {
   clients[event.ProcessID] = event
  }
 }
 if tftRunning {
  s.lowerTFTCompanionClientPriority(clients)
  return
 }
 s.restoreTFTClientPriorities()
}

// lowerTFTCompanionClientPriority 在任一触发进程运行期间，将 LeagueClient.exe 调整为低（IDLE），
// 只使用已经建立的管理员会话，不会因自动优化再次弹出 UAC。
func (s *Service) lowerTFTCompanionClientPriority(clients map[uint32]processwatch.Event) {
 if len(clients) == 0 {
  return
 }
 s.priorityMu.Lock()
 defer s.priorityMu.Unlock()
 if s.priorityRestore == nil {
  s.priorityRestore = make(map[uint32]priorityRestoreRecord)
 }
 for pid, event := range clients {
  if record, exists := s.priorityRestore[pid]; exists {
   if !strings.EqualFold(record.ProcessName, "LeagueClient.exe") {
    continue
   }
   state, err := elevation.ReadPriorityIfConnected(pid)
   if err != nil {
    s.logger.Warn("读取 LOL 客户端优先级失败，暂不重复调整", "pid", pid, "error", err)
    continue
   }
   if state.CreationTime100ns != record.CreationTime100ns {
    delete(s.priorityRestore, pid)
    if err = s.persistPriorityRecordsLocked(); err != nil {
     s.logger.Error("清理过期 LOL 客户端优先级记录失败", "pid", pid, "error", err)
    }
   } else if state.PriorityClass == record.AppliedPriority &&
    strings.EqualFold(filepath.Clean(state.ExecutablePath), filepath.Clean(record.ExecutablePath)) {
    continue
   } else {
    delete(s.priorityRestore, pid)
    if err = s.persistPriorityRecordsLocked(); err != nil {
     s.logger.Error("清理外部修改的 LOL 客户端优先级记录失败", "pid", pid, "error", err)
    }
    s.logger.Warn("LOL 客户端优先级已被外部修改，不覆盖该修改", "pid", pid, "current_priority", state.PriorityClass)
    continue
   }
  }

  state, err := elevation.ReadPriorityIfConnected(pid)
  if err != nil {
   s.logger.Warn("读取 LOL 客户端优先级失败，跳过自动优化", "pid", pid, "error", err)
   continue
  }
  if state.ExecutablePath == "" || !strings.EqualFold(filepath.Base(state.ExecutablePath), "LeagueClient.exe") {
   s.logger.Warn("LOL 客户端映像名称不匹配，跳过自动优化", "pid", pid, "path", state.ExecutablePath)
   continue
  }
  if event.ExecutablePath != "" && !strings.EqualFold(filepath.Clean(event.ExecutablePath), filepath.Clean(state.ExecutablePath)) {
   s.logger.Warn("LOL 客户端映像路径与监控记录不一致，跳过自动优化", "pid", pid)
   continue
  }
  if state.PriorityClass == priority.PriorityIdle {
   continue
  }
  if state.PriorityClass != priority.PriorityNormal && state.PriorityClass != priority.PriorityAboveNormal {
   s.logger.Warn("LOL 客户端当前为特殊优先级，跳过自动优化", "pid", pid, "priority", state.PriorityClass)
   continue
  }

  record := priorityRestoreRecord{
   PID: pid,
   ProcessName: event.ProcessName,
   ExecutablePath: state.ExecutablePath,
   CreationTime100ns: state.CreationTime100ns,
   OriginalPriority: state.PriorityClass,
   AppliedPriority: priority.PriorityIdle,
   AppliedAt: time.Now().UTC().Format(time.RFC3339Nano),
  }
  s.priorityRestore[pid] = record
  if err = s.persistPriorityRecordsLocked(); err != nil {
   delete(s.priorityRestore, pid)
   s.logger.Error("保存 LOL 客户端原优先级失败，取消自动调整", "pid", pid, "error", err)
   continue
  }
  if err = elevation.RestorePriorityClass(pid, state.CreationTime100ns, priority.PriorityIdle); err != nil {
   delete(s.priorityRestore, pid)
   if persistErr := s.persistPriorityRecordsLocked(); persistErr != nil {
    s.logger.Error("清理未应用的 LOL 客户端优先级记录失败", "pid", pid, "error", persistErr)
   }
   s.logger.Warn("自动降低 LOL 客户端优先级失败", "pid", pid, "error", err)
   continue
  }
  s.appendPriorityHistoryEvent(pid, event.ProcessName, fmt.Sprintf("检测到 TFT/LOL 游戏进程，已将 LOL 客户端优先级从 %s 调整为低（IDLE）。", priorityLabel(state.PriorityClass)))
  s.logger.Info("检测到 TFT/LOL 游戏进程，已将 LOL 客户端调整为低（IDLE）优先级", "pid", pid, "path", state.ExecutablePath, "original_priority", state.PriorityClass, "applied_priority", priority.PriorityIdle)
 }
}

// restoreTFTClientPriorities 在三个触发进程全部退出、进程监控停止或监听异常时恢复 LOL 客户端原优先级。
func (s *Service) restoreTFTClientPriorities() {
 s.monitorMu.RLock()
 activeClients := make(map[uint32]struct{})
 for _, event := range s.monitorStatus.ActiveProcesses {
  if strings.EqualFold(event.ProcessName, "LeagueClient.exe") {
   activeClients[event.ProcessID] = struct{}{}
  }
 }
 s.monitorMu.RUnlock()

 s.priorityMu.Lock()
 defer s.priorityMu.Unlock()
 changed := false
 for pid, record := range s.priorityRestore {
  if !strings.EqualFold(record.ProcessName, "LeagueClient.exe") {
   continue
  }
  if _, active := activeClients[pid]; !active {
   delete(s.priorityRestore, pid)
   changed = true
   s.logger.Info("LOL 客户端已退出，清理其自动优先级恢复记录", "pid", pid)
   continue
  }
  state, err := elevation.ReadPriorityIfConnected(pid)
  if err != nil {
   s.logger.Warn("恢复 LOL 客户端原优先级失败，保留恢复记录以便重试", "pid", pid, "error", err)
   continue
  }
  if state.CreationTime100ns != record.CreationTime100ns ||
   !strings.EqualFold(filepath.Clean(state.ExecutablePath), filepath.Clean(record.ExecutablePath)) {
   delete(s.priorityRestore, pid)
   changed = true
   s.logger.Warn("跳过 LOL 客户端优先级恢复：进程身份已变化", "pid", pid)
   continue
  }
  if state.PriorityClass == record.AppliedPriority {
   if err = elevation.RestorePriorityClass(pid, record.CreationTime100ns, record.OriginalPriority); err != nil {
    s.logger.Warn("恢复 LOL 客户端原优先级失败，保留恢复记录以便重试", "pid", pid, "error", err)
    continue
   }
   s.appendPriorityHistoryEvent(pid, record.ProcessName, fmt.Sprintf("TFT/LOL 游戏进程已全部退出，LOL 客户端优先级已从低（IDLE）恢复为 %s。", priorityLabel(record.OriginalPriority)))
   s.logger.Info("已恢复 LOL 客户端原优先级", "pid", pid, "priority", record.OriginalPriority)
  } else {
   s.logger.Warn("跳过 LOL 客户端优先级恢复：当前值已被外部修改", "pid", pid, "current_priority", state.PriorityClass)
  }
  delete(s.priorityRestore, pid)
  changed = true
 }
 if changed {
  if err := s.persistPriorityRecordsLocked(); err != nil {
   s.logger.Error("保存 LOL 客户端优先级恢复记录失败", "error", err)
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
  update := s.appendMonitorEventLocked(stopped)
  s.monitorMu.Unlock()
  s.emitMonitorUpdate(update)
 } else {
  s.monitorMu.Unlock()
 }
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

