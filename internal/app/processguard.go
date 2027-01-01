package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dongguo4812/ACE-Manager/internal/elevation"
	"github.com/dongguo4812/ACE-Manager/internal/processguard"
)

// ScanGuardProcesses 手动扫描当前 Windows 进程；扫描本身不会结束任何进程。
func (s *Service) ScanGuardProcesses() ([]processguard.Process,error) {
	return processguard.Scan()
}

func (s *Service) GetProcessGuardStatus() processguard.Status {
	s.guardMu.Lock()
	defer s.guardMu.Unlock()
	status:=s.guardStatus
	status.Rules=append([]processguard.Rule(nil),s.guardStatus.Rules...)
	status.History=append([]processguard.Record(nil),s.guardStatus.History...)
	return status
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
	return nil
}

func (s *Service) SetProcessGuardEnabled(enabled bool) error {
	s.guardMu.Lock();defer s.guardMu.Unlock()
	if enabled&&len(s.guardStatus.Rules)==0{return fmt.Errorf("拦截列表为空，请先扫描并添加目标进程")}
	s.guardStatus.Enabled=enabled
	if enabled{s.startProcessGuardLocked()}else{s.guard.Stop();s.guardStatus.Watching=false}
	return s.persistProcessGuardLocked()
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
	handler := func(p processguard.Process) {
		// Rules are matched only by normalized full executable path.
		// Do not stop at the first same-name rule: multiple directories may
		// contain executables with the same basename.
		var matchedRule *processguard.Rule
		nameMatched := false
		for i := range rules {
			if strings.EqualFold(strings.TrimSpace(rules[i].Name), strings.TrimSpace(p.Name)) {
				nameMatched = true
			}
			if processguard.Match(rules[i], p, processguard.Process{}) {
				matchedRule = &rules[i]
				break
			}
		}
		if !nameMatched {
			return
		}

		s.logger.Info("进程存在监控发现规则进程", "name", p.Name, "pid", p.PID, "parent_pid", p.ParentPID, "path", p.Path, "creation_time", p.CreationTime)
		record := processguard.Record{
			Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
			Name: p.Name, PID: p.PID, ParentPID: p.ParentPID,
			ParentName: p.ParentName, Path: p.Path,
		}
		switch {
		case p.Path == "":
			record.Result = "失败"
			record.Detail = "已发现目标进程，但无法读取完整映像路径"
		case matchedRule == nil:
			record.Result = "跳过"
			record.Detail = "进程名称相同，但完整路径与所有对应拦截规则均不一致"
		case processguard.IsProtected(p.Name):
			record.Result = "拒绝"
			record.Detail = "核心进程保护"
		default:
			if killErr := elevation.TerminateProcess(p.PID, p.Path); killErr != nil {
				record.Result = "失败"
				record.Detail = killErr.Error()
			} else {
				record.Result = "已结束"
				record.Detail = "进程存在监控发现后已结束"
			}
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
		s.logger.Info("进程启动限制处理结果", "name", p.Name, "pid", p.PID, "parent_pid", p.ParentPID, "path", p.Path, "result", record.Result, "detail", record.Detail)
	}
	err := s.guard.Start(context.Background(), rules, func(ctx context.Context, rules []processguard.Rule, onProcess func(processguard.Process)) error {
		s.logger.Info("正在请求管理员辅助进程启动进程存在状态监控", "rule_count", len(rules), "rules", rules)
		stop, startErr := elevation.StartProcessGuardMonitor(ctx, rules, onProcess, func(message string) {
			s.logger.Info("进程启动限制监控诊断", "detail", message)
		}, func(watchErr error) {
			s.guardMu.Lock()
			s.guardStatus.Error = watchErr.Error()
			s.guardStatus.Watching = false
			s.guardMu.Unlock()
			s.logger.Error("进程存在状态监控异常", "error", watchErr)
		})
		if startErr != nil {
			s.guardMu.Lock()
			s.guardStatus.Error = startErr.Error()
			s.guardStatus.Watching = false
			s.guardMu.Unlock()
			s.logger.Error("启动管理员进程存在状态监控失败", "error", startErr)
			return startErr
		}
		<-ctx.Done()
		stop()
		return nil
	}, handler)
	if err != nil {
		s.guardStatus.Error = err.Error()
		s.logger.Error("启动进程启动限制监听失败", "error", err)
		return
	}
	s.guardStatus.Watching = true
	s.guardStatus.Error = ""
	s.logger.Info("进程存在状态监控启动请求已接受；等待管理员辅助进程确认轮询就绪", "rule_count", len(rules), "rules", rules)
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
