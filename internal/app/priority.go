package app

import (
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "strings"
 "time"
 "github.com/dongguo4812/ACE-Manager/internal/elevation"
 "github.com/dongguo4812/ACE-Manager/internal/processwatch"
 "github.com/dongguo4812/ACE-Manager/internal/priority"
)

func(s *Service)persistPriorityRecordsLocked()error{
 data,err:=json.MarshalIndent(s.priorityRestore,"","  ")
 if err!=nil{return fmt.Errorf("编码优先级恢复记录失败: %w",err)}
 tmp:=s.priorityRestorePath+".tmp"
 if err=os.WriteFile(tmp,data,0600);err!=nil{return fmt.Errorf("写入优先级恢复记录失败: %w",err)}
 if err=os.Rename(tmp,s.priorityRestorePath);err!=nil{_ = os.Remove(tmp);return fmt.Errorf("保存优先级恢复记录失败: %w",err)}
 return nil
}

// priorityPolicyKey 使用完整映像路径作为持久策略键，避免 PID 重启变化导致设置丢失。
func priorityPolicyKey(path string)string{return strings.ToLower(filepath.Clean(strings.TrimSpace(path)))}
func(s *Service)persistPriorityPoliciesLocked()error{
 data,err:=json.MarshalIndent(s.priorityPolicies,"","  ");if err!=nil{return fmt.Errorf("编码持久化优先级设置失败: %w",err)}
 tmp:=s.priorityPolicyPath+".tmp";if err=os.WriteFile(tmp,data,0600);err!=nil{return fmt.Errorf("写入持久化优先级设置失败: %w",err)}
 if err=os.Rename(tmp,s.priorityPolicyPath);err!=nil{_ = os.Remove(tmp);return fmt.Errorf("保存持久化优先级设置失败: %w",err)};return nil
}
func(s *Service)restorePersistedPriorityPolicies()error{
 data,err:=os.ReadFile(s.priorityPolicyPath);if errors.Is(err,os.ErrNotExist){return nil};if err!=nil{return err}
 if err=json.Unmarshal(data,&s.priorityPolicies);err!=nil{return fmt.Errorf("解析持久化优先级设置失败: %w",err)}
 if s.priorityPolicies==nil{s.priorityPolicies=map[string]priorityPolicyRecord{}};return nil
}
func(s *Service)applyPersistedPriorityPolicy(event processwatch.Event){
 if !strings.EqualFold(event.ProcessName,"SGuard64.exe")||event.ProcessID==0||strings.TrimSpace(event.ExecutablePath)==""{return}
 key:=priorityPolicyKey(event.ExecutablePath);s.priorityMu.Lock();defer s.priorityMu.Unlock()
 policy,ok:=s.priorityPolicies[key];if !ok||policy.PriorityClass!=priority.PriorityIdle{return}
 if err:=s.requireManuallyVerifiedACEInstance(event.ExecutablePath);err!=nil{s.logger.Warn("跳过自动应用 ACE 优先级：实例核验未通过","pid",event.ProcessID,"path",event.ExecutablePath,"error",err);return}
 state,err:=elevation.ReadPriority(event.ProcessID);if err!=nil{s.logger.Warn("自动应用 ACE 优先级失败：读取当前值失败","pid",event.ProcessID,"error",err);return}
 if state.ExecutablePath==""||!strings.EqualFold(filepath.Clean(state.ExecutablePath),filepath.Clean(event.ExecutablePath)){s.logger.Warn("跳过自动应用 ACE 优先级：映像路径不匹配","pid",event.ProcessID);return}
 if state.PriorityClass!=policy.PriorityClass{
  if state.PriorityClass!=priority.PriorityNormal&&state.PriorityClass!=priority.PriorityAboveNormal&&state.PriorityClass!=priority.PriorityBelowNormal{s.logger.Warn("跳过自动应用 ACE 优先级：当前为特殊优先级","pid",event.ProcessID,"priority",state.PriorityClass);return}
  if err=elevation.SetPriorityClass(event.ProcessID,state.CreationTime100ns,policy.PriorityClass);err!=nil{s.logger.Warn("自动应用 ACE 低（IDLE）优先级失败","pid",event.ProcessID,"error",err);return}
 }
 s.priorityRestore[event.ProcessID]=priorityRestoreRecord{PID:event.ProcessID,ProcessName:event.ProcessName,ExecutablePath:event.ExecutablePath,CreationTime100ns:state.CreationTime100ns,OriginalPriority:state.PriorityClass,AppliedPriority:policy.PriorityClass,AppliedAt:time.Now().UTC().Format(time.RFC3339Nano)}
 if err=s.persistPriorityRecordsLocked();err!=nil{s.logger.Error("保存自动应用优先级的进程记录失败","pid",event.ProcessID,"error",err)}
 s.logger.Info("已自动重新应用持久化 ACE 进程优先级","pid",event.ProcessID,"path",event.ExecutablePath,"priority",policy.PriorityClass)
}
// ApplyACEProcessPriority 仅对监控中确认的 ACE 进程应用低（IDLE）优先级，并先持久化原值以便恢复。
func(s *Service)ApplyACEProcessPriority(pid uint32)error{
 s.monitorMu.RLock()
 allowed:=s.monitorStatus.State=="running"
 var target processwatch.Event
 for _,event:=range s.monitorStatus.ActiveProcesses{if event.ProcessID==pid&&(strings.EqualFold(event.ProcessName,"SGuard64.exe")||strings.EqualFold(event.ProcessName,"SGuardSvc64.exe")){target=event;break}}
 s.monitorMu.RUnlock()
 if !allowed{return fmt.Errorf("请先启动进程监控")}
 if target.ProcessID==0||!strings.EqualFold(target.ProcessName,"SGuard64.exe"){return fmt.Errorf("仅允许调整当前监控到的 SGuard64.exe 进程")}
 if strings.TrimSpace(target.ExecutablePath)==""{return fmt.Errorf("无法读取进程映像路径，拒绝调整未知实例")}
 if err:=s.requireManuallyVerifiedACEInstance(target.ExecutablePath);err!=nil{return err}
 s.priorityMu.Lock()
 defer s.priorityMu.Unlock()
 state,err:=elevation.ReadPriority(pid)
 if err!=nil{return err}
 if record,ok:=s.priorityRestore[pid];ok&&record.CreationTime100ns==state.CreationTime100ns {
  if state.PriorityClass==record.AppliedPriority{return fmt.Errorf("该进程已经由 ACE Manager 设置为低（IDLE）优先级")}
  return fmt.Errorf("该进程已有 ACE Manager 优先级调整记录，请先恢复原优先级")
 }
 if state.ExecutablePath==""||!strings.EqualFold(filepath.Clean(state.ExecutablePath),filepath.Clean(target.ExecutablePath)){return fmt.Errorf("进程实际映像路径与已核验实例不一致，拒绝调整")}
 if state.PriorityClass==priority.PriorityIdle{return fmt.Errorf("进程已经处于低优先级（低），无需重复调整")}
 if state.PriorityClass!=priority.PriorityNormal&&state.PriorityClass!=priority.PriorityAboveNormal&&state.PriorityClass!=priority.PriorityBelowNormal{return fmt.Errorf("当前进程优先级不属于正常、高于正常或低于正常等级，为避免改变特殊优先级，拒绝自动调整")}
 record:=priorityRestoreRecord{PID:pid,ProcessName:target.ProcessName,ExecutablePath:target.ExecutablePath,CreationTime100ns:state.CreationTime100ns,OriginalPriority:state.PriorityClass,AppliedPriority:priority.PriorityIdle,AppliedAt:time.Now().UTC().Format(time.RFC3339Nano)}
 s.priorityRestore[pid]=record
 if err=s.persistPriorityRecordsLocked();err!=nil{delete(s.priorityRestore,pid);return err}
 if err=elevation.SetPriorityClass(pid,state.CreationTime100ns,record.AppliedPriority);err!=nil{delete(s.priorityRestore,pid);_ = s.persistPriorityRecordsLocked();return err}
 policyKey:=priorityPolicyKey(target.ExecutablePath)
 s.priorityPolicies[policyKey]=priorityPolicyRecord{ExecutablePath:target.ExecutablePath,PriorityClass:priority.PriorityIdle,UpdatedAt:time.Now().UTC().Format(time.RFC3339Nano)}
 if err=s.persistPriorityPoliciesLocked();err!=nil{delete(s.priorityPolicies,policyKey);delete(s.priorityRestore,pid);_ = s.persistPriorityRecordsLocked();return fmt.Errorf("优先级已调整，但保存重启后自动应用设置失败: %w",err)}
 s.logger.Warn("已按用户请求调整 ACE 进程优先级，并保存为持久策略","process_name",target.ProcessName,"pid",pid,"original_priority",state.PriorityClass,"applied_priority",record.AppliedPriority)
 return nil
}

// restorePriorityLocked 只在进程身份未变且当前值仍是本工具设置值时恢复，避免覆盖其他程序的后续修改。
func(s *Service)restorePriorityLocked(pid uint32)error{
	return s.restorePriorityLockedWithMode(pid, false)
}

func(s *Service)restorePriorityLockedWithMode(pid uint32, noPrompt bool)error{
	record,ok:=s.priorityRestore[pid]
	if !ok{return nil}
	var state priority.PriorityState
	var err error
	if noPrompt {
		state,err=elevation.ReadPriorityIfConnected(pid)
	} else {
		state,err=elevation.ReadPriority(pid)
	}
	if err!=nil{return fmt.Errorf("读取待恢复进程优先级失败，恢复记录将保留以便下次重试: %w",err)}
	if state.CreationTime100ns!=record.CreationTime100ns{
		delete(s.priorityRestore,pid)
		_ = s.persistPriorityRecordsLocked()
		s.logger.Warn("跳过优先级恢复：PID 已被其他进程复用","pid",pid)
		return nil
	}
	if state.PriorityClass==record.AppliedPriority{
		if noPrompt {
			err=elevation.RestorePriorityClass(pid,record.CreationTime100ns,record.OriginalPriority)
		} else {
			err=elevation.SetPriorityClass(pid,record.CreationTime100ns,record.OriginalPriority)
		}
		if err!=nil{return err}
	}else{
		s.logger.Warn("跳过优先级恢复：当前值已被外部修改","pid",pid,"current_priority",state.PriorityClass)
	}
	delete(s.priorityRestore,pid)
	if err=s.persistPriorityRecordsLocked();err!=nil{return err}
	s.logger.Info("ACE 进程优先级恢复处理完成","pid",pid,"process_name",record.ProcessName)
	return nil
}


func(s *Service)RestoreACEProcessPriority(pid uint32)error{
 s.priorityMu.Lock();defer s.priorityMu.Unlock()
 record,ok:=s.priorityRestore[pid];if !ok{return fmt.Errorf("没有可恢复的 ACE Manager 优先级记录")}
 if err:=s.restorePriorityLocked(pid);err!=nil{return err}
 key:=priorityPolicyKey(record.ExecutablePath);delete(s.priorityPolicies,key)
 if err:=s.persistPriorityPoliciesLocked();err!=nil{return fmt.Errorf("当前进程已恢复，但删除持久化优先级设置失败: %w",err)}
 s.logger.Info("已恢复原优先级并取消该 ACE 实例的重启后自动应用策略","path",record.ExecutablePath);return nil
}

func(s *Service)restoreAllACEProcessPriorities()error{
 s.priorityMu.Lock()
 defer s.priorityMu.Unlock()
 var firstErr error
 for pid:=range s.priorityRestore{if err:=s.restorePriorityLockedWithMode(pid,true);err!=nil&&firstErr==nil{firstErr=err}}
 return firstErr
}

func(s *Service)restorePersistedPriorities()error{
 s.priorityMu.Lock()
 defer s.priorityMu.Unlock()
 data,err:=os.ReadFile(s.priorityRestorePath)
 if errors.Is(err,os.ErrNotExist){return nil}
 if err!=nil{return err}
 if err=json.Unmarshal(data,&s.priorityRestore);err!=nil{return fmt.Errorf("解析优先级恢复记录失败: %w",err)}
 if s.priorityRestore==nil{s.priorityRestore=map[uint32]priorityRestoreRecord{}}
 // 启动时只载入恢复记录，不自动触发 UAC；用户执行需要管理员权限的操作后复用同一 Helper。
 return nil
}


