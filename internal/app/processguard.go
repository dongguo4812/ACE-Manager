package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dongguo4812/ACE-Manager/internal/elevation"
	"github.com/dongguo4812/ACE-Manager/internal/processguard"
)

// ScanGuardProcesses 手动扫描当前 Windows 进程；扫描本身不会结束任何进程。
func (s *Service) ScanGuardProcesses() ([]processguard.Process,error) {
	return processguard.Scan()
}

func cloneProcessGuardStatus(status processguard.Status) processguard.Status {
	status.Rules = append([]processguard.Rule(nil), status.Rules...)
	status.History = append([]processguard.Record(nil), status.History...)
	return status
}

func (s *Service) GetProcessGuardStatus() processguard.Status {
	s.guardMu.Lock()
	defer s.guardMu.Unlock()
	return cloneProcessGuardStatus(s.guardStatus)
}

// publishProcessGuardStatusLocked sends the latest in-memory status to the frontend.
// The caller must hold guardMu. It deliberately does not read the persisted configuration file.
func (s *Service) publishProcessGuardStatusLocked() {
	if s.guardEventEmitter != nil {
		s.guardEventEmitter(cloneProcessGuardStatus(s.guardStatus))
	}
}

// publishProcessGuardStatus publishes after the caller has released guardMu.
func (s *Service) publishProcessGuardStatus() {
	s.guardMu.Lock()
	s.publishProcessGuardStatusLocked()
	s.guardMu.Unlock()
}

// AddProcessGuardRules 将用户选中的进程转换为仅按完整映像路径匹配的规则，并立即更新进程存在状态监控。
func (s *Service) AddProcessGuardRules(selected []processguard.Process) error {
	if len(selected) == 0 {
		return fmt.Errorf("请先选择要加入拦截列表的进程")
	}

	// Validate each selected PID directly. A second full process scan can
	// return a different snapshot while processes are starting/exiting and
	// should not be used as the identity check for a user-selected row.
	verified := make([]processguard.Process, 0, len(selected))
	for _, snapshot := range selected {
		current, err := processguard.VerifyProcessIdentity(snapshot)
		if err != nil {
			return err
		}
		verified = append(verified, current)
	}

	s.guardMu.Lock()
	defer s.guardMu.Unlock()
	nextRules := append([]processguard.Rule(nil), s.guardStatus.Rules...)
	for _, p := range verified {
		rule, err := processguard.NormalizeRule(p, processguard.Process{})
		if err != nil {
			return err
		}
		duplicate := false
		for _, existing := range nextRules {
			if strings.EqualFold(filepath.Clean(existing.Path), filepath.Clean(rule.Path)) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			nextRules = append(nextRules, rule)
		}
	}

	previous := s.guardStatus.Rules
	s.guardStatus.Rules = nextRules
	if err := s.persistProcessGuardLocked(); err != nil {
		s.guardStatus.Rules = previous
		return err
	}
	if s.guardStatus.Enabled {
		s.restartProcessGuardLocked()
	}
	s.publishProcessGuardStatusLocked()
	return nil
}

func (s *Service) RemoveProcessGuardRule(path string) error {
	s.guardMu.Lock()
	previousRules:=s.guardStatus.Rules
	previousEnabled:=s.guardStatus.Enabled
	kept:=make([]processguard.Rule,0,len(previousRules))
	for _,r:=range previousRules { if !strings.EqualFold(filepath.Clean(r.Path),filepath.Clean(path)) { kept=append(kept,r) } }
	s.guardStatus.Rules=kept
	if len(kept)==0 { s.guardStatus.Enabled=false }
	if err:=s.persistProcessGuardLocked();err!=nil { s.guardStatus.Rules=previousRules;s.guardStatus.Enabled=previousEnabled;s.guardMu.Unlock();return err }
	enabled:=s.guardStatus.Enabled
	if enabled { s.restartProcessGuardLocked() }
	s.guardMu.Unlock()
	if !enabled { s.guard.Stop();s.guardMu.Lock();s.guardStatus.Watching=false;persistErr:=s.persistProcessGuardLocked();s.guardMu.Unlock();if persistErr!=nil{return persistErr} }
	s.publishProcessGuardStatus()
	return nil
}

func (s *Service) SetProcessGuardEnabled(enabled bool) error {
	s.guardMu.Lock();defer s.guardMu.Unlock()
	if enabled&&len(s.guardStatus.Rules)==0{return fmt.Errorf("拦截列表为空，请先扫描并添加目标进程")}
	s.guardStatus.Enabled=enabled
	if enabled{s.startProcessGuardLocked()}else{s.guard.Stop();s.guardStatus.Watching=false}
	if err := s.persistProcessGuardLocked(); err != nil { return err }
	s.publishProcessGuardStatusLocked()
	return nil
}

func (s *Service) restartProcessGuardLocked() {
	s.guard.Stop()
	s.guardStatus.Watching=false
	s.startProcessGuardLocked()
}

func (s *Service) startProcessGuardLocked() {
	if !s.guardStatus.Enabled || len(s.guardStatus.Rules) == 0 {
		return
	}
	rules := append([]processguard.Rule(nil), s.guardStatus.Rules...)
	type guardInstanceKey struct { pid uint32; creationTime uint64 }
	type guardPending struct { exited chan struct{}; once sync.Once }
	var pendingMu sync.Mutex
	pending := make(map[guardInstanceKey]*guardPending)
	var watcherCtx context.Context
	var watcherCtxMu sync.RWMutex

	recordResult := func(p processguard.Process, result, detail string) {
		record := processguard.Record{
			Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
			Name: p.Name, PID: p.PID, ParentPID: p.ParentPID,
			ParentName: p.ParentName, Path: p.Path,
			Result: result, Detail: detail,
		}
		s.guardMu.Lock()
		s.guardStatus.History = append(s.guardStatus.History, record)
		if len(s.guardStatus.History) > 100 {
			s.guardStatus.History = append([]processguard.Record(nil), s.guardStatus.History[len(s.guardStatus.History)-100:]...)
		}
		if saveErr := s.persistProcessGuardLocked(); saveErr != nil {
			s.logger.Error("保存进程拦截历史失败", "error", saveErr)
		}
		s.guardMu.Unlock()
		s.publishProcessGuardStatus()
		s.logger.Info("进程启动限制处理结果", "name", p.Name, "pid", p.PID, "path", p.Path, "result", result, "detail", detail)
	}

	handler := func(p processguard.Process) {
		key := guardInstanceKey{pid:p.PID, creationTime:p.CreationTime}
		if p.EventType == "stop" {
			pendingMu.Lock()
			if state := pending[key]; state != nil {
				state.once.Do(func(){ close(state.exited) })
			}
			pendingMu.Unlock()
			return
		}
		if p.EventType != "start" {
			return
		}

		matched := false
		for i := range rules {
			if processguard.Match(rules[i], p, processguard.Process{}) {
				matched = true
				break
			}
		}
		if !matched { return }
		s.logger.Info("WMI 监听到规则进程启动", "name", p.Name, "pid", p.PID, "path", p.Path, "creation_time", p.CreationTime)

		if p.Path == "" || p.CreationTime == 0 {
			recordResult(p, "失败", "已监听到目标进程，但无法读取完整映像路径或创建时间，无法安全确认进程身份")
			return
		}
		if processguard.IsProtected(p.Name) {
			recordResult(p, "拒绝", "核心进程保护")
			return
		}

		state := &guardPending{exited:make(chan struct{})}
		pendingMu.Lock()
		if pending[key] != nil {
			pendingMu.Unlock()
			return
		}
		pending[key] = state
		pendingMu.Unlock()

		go func() {
			watcherCtxMu.RLock()
			retryCtx := watcherCtx
			watcherCtxMu.RUnlock()
			result, detail := "失败", "达到最大重试次数后进程仍未退出"
			cancelled := false
			attempts := 0
			for {
				select {
				case <-retryCtx.Done():
					cancelled = true
					goto finished
				case <-state.exited:
					result, detail = "已结束", "收到 WMI 进程退出事件，已确认目标进程退出"
					goto finished
				default:
				}

				attempts++
				if killErr := elevation.TerminateProcess(p.PID, p.Path, p.CreationTime); killErr != nil {
					s.logger.Warn("关闭目标进程请求失败", "pid", p.PID, "attempt", attempts, "error", killErr)
				} else {
					s.logger.Info("已向目标进程发送关闭请求，等待退出确认", "pid", p.PID, "attempt", attempts)
				}

				timer := time.NewTimer(10 * time.Second)
				select {
				case <-retryCtx.Done():
					timer.Stop()
					cancelled = true
					goto finished
				case <-state.exited:
					timer.Stop()
					result, detail = "已结束", "收到 WMI 进程退出事件，已确认目标进程退出"
					goto finished
				case <-timer.C:
				}

				running, checkErr := elevation.IsProcessRunning(p.PID, p.Path, p.CreationTime)
				if checkErr == nil && !running {
					result, detail = "已结束", "进程退出事件未及时送达；10 秒身份检查已确认原进程退出"
					goto finished
				}
				if checkErr != nil {
					s.logger.Warn("检查目标进程退出状态失败", "pid", p.PID, "attempt", attempts, "error", checkErr)
					detail = "无法确认进程退出状态: " + checkErr.Error()
				} else {
					detail = "目标进程仍在运行"
				}
				if attempts >= 4 {
					if checkErr != nil {
						detail = "初次关闭及三次重试后仍无法确认进程退出: " + checkErr.Error()
					} else {
						detail = "初次关闭及三次重试后，目标进程仍在运行"
					}
					goto finished
				}
			}

		finished:
			pendingMu.Lock()
			if pending[key] == state { delete(pending, key) }
			pendingMu.Unlock()
			if !cancelled {
				recordResult(p, result, detail)
			}
		}()
	}
	err := s.guard.Start(context.Background(), rules, func(ctx context.Context, rules []processguard.Rule, onProcess func(processguard.Process)) error {
		watcherCtxMu.Lock()
		watcherCtx = ctx
		watcherCtxMu.Unlock()
		s.logger.Info("正在请求管理员辅助进程启动进程存在状态监控", "rule_count", len(rules), "rules", rules)
		stop, startErr := elevation.StartProcessGuardMonitor(ctx, rules, onProcess, func(message string) {
			s.logger.Info("进程启动限制监控诊断", "detail", message)
		}, func(watchErr error) {
			s.guardMu.Lock()
			s.guardStatus.Error = watchErr.Error()
			s.guardStatus.Watching = false
			s.guardMu.Unlock()
			s.publishProcessGuardStatus()
			s.logger.Error("进程存在状态监控异常", "error", watchErr)
		})
		if startErr != nil {
			s.guardMu.Lock()
			s.guardStatus.Error = startErr.Error()
			s.guardStatus.Watching = false
			s.guardMu.Unlock()
			s.publishProcessGuardStatus()
			s.logger.Error("启动管理员进程存在状态监控失败", "error", startErr)
			return startErr
		}
		<-ctx.Done()
		stop()
		return nil
	}, handler)
	if err != nil {
		s.guardStatus.Error = err.Error()
		s.publishProcessGuardStatusLocked()
		s.logger.Error("启动进程启动限制监听失败", "error", err)
		return
	}
	s.guardStatus.Watching = true
	s.guardStatus.Error = ""
	s.logger.Info("进程存在状态监控启动请求已接受；等待管理员辅助进程确认 WMI 事件订阅就绪", "rule_count", len(rules), "rules", rules)
}

func (s *Service) loadProcessGuard() error {
	data,err:=os.ReadFile(s.guardRulesPath)
	if os.IsNotExist(err){return nil};if err!=nil{return err}
	var status processguard.Status
	if err=json.Unmarshal(data,&status);err!=nil{return fmt.Errorf("解析进程启动限制配置失败: %w",err)}
	if status.Rules==nil{status.Rules=[]processguard.Rule{}}
	if status.History==nil{status.History=[]processguard.Record{}}
	s.guardMu.Lock();s.guardStatus=status
	if status.Enabled{s.startProcessGuardLocked()}
	s.guardMu.Unlock()
	return nil
}

func (s *Service) persistProcessGuardLocked() error {
	data,err:=json.MarshalIndent(s.guardStatus,"","  ");if err!=nil{return err}
	if err=os.MkdirAll(filepath.Dir(s.guardRulesPath),0700);err!=nil{return err}
	tmp:=s.guardRulesPath+".tmp"
	if err=os.WriteFile(tmp,data,0600);err!=nil{return err}
	if err=os.Rename(tmp,s.guardRulesPath);err!=nil{_ = os.Remove(tmp);return err}
	return nil
}
