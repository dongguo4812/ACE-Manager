package processguard

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

type Process struct {
	PID uint32 `json:"pid"`
	ParentPID uint32 `json:"parentPid"`
	Name string `json:"name"`
	Path string `json:"path"`
	ParentName string `json:"parentName,omitempty"`
	ParentPath string `json:"parentPath,omitempty"`
	CreationTime uint64 `json:"creationTime"`
}

type Rule struct {
	Name string `json:"name"`
	Path string `json:"path"`
	ParentName string `json:"parentName,omitempty"`
	ParentPath string `json:"parentPath,omitempty"`
	AddedAt string `json:"addedAt"`
}

type Record struct {
	Timestamp string `json:"timestamp"`
	Name string `json:"name"`
	PID uint32 `json:"pid"`
	ParentPID uint32 `json:"parentPid"`
	ParentName string `json:"parentName"`
	Path string `json:"path"`
	Result string `json:"result"`
	Detail string `json:"detail,omitempty"`
}

type Status struct {
	Enabled bool `json:"enabled"`
	Watching bool `json:"watching"`
	Rules []Rule `json:"rules"`
	History []Record `json:"history"`
	Error string `json:"error,omitempty"`
}

type Watcher func(context.Context, []Rule, func(Process)) error

type Guard struct {
	mu sync.Mutex
	cancel context.CancelFunc
	done chan struct{}
}

func (g *Guard) Start(parent context.Context, rules []Rule, watcher Watcher, onProcess func(Process)) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cancel != nil { return fmt.Errorf("进程启动限制监控已经启动") }
	if len(rules)==0 { return fmt.Errorf("拦截列表为空") }
	ctx,cancel:=context.WithCancel(parent)
	g.cancel=cancel
	g.done=make(chan struct{})
	go func(){
		defer close(g.done)
		_ = watcher(ctx, append([]Rule(nil),rules...),onProcess)
	}()
	return nil
}

func (g *Guard) Stop() {
	g.mu.Lock()
	cancel,done:=g.cancel,g.done
	g.cancel=nil;g.done=nil
	g.mu.Unlock()
	if cancel!=nil { cancel(); _ = done }
}

func NormalizeRule(p Process, parent Process) (Rule,error) {
	name:=strings.TrimSpace(p.Name)
	path:=strings.TrimSpace(p.Path)
	if p.PID==0 || p.CreationTime==0 || name=="" || path=="" { return Rule{},fmt.Errorf("进程缺少 PID、创建时间、名称或完整映像路径，不能安全加入拦截列表") }
	if IsProtected(name) { return Rule{},fmt.Errorf("%s 属于受保护的 LOL/TFT/ACE 核心进程，禁止加入拦截列表",name) }
	return Rule{Name:name,Path:path,ParentName:parent.Name,ParentPath:parent.Path,AddedAt:time.Now().UTC().Format(time.RFC3339Nano)},nil
}

func IsProtected(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "sguard64.exe","sguardsvc64.exe","leagueclient.exe","leagueclientux.exe","league of legends.exe","riotclientservices.exe","riotclientux.exe","tfttencentclient.exe","tfttencentclient-win64-shipping.exe":
		return true
	default:return false
	}
}

func Match(rule Rule,p Process,parent Process) bool {
	if !strings.EqualFold(rule.Name,p.Name) || !strings.EqualFold(strings.TrimSpace(rule.Path),strings.TrimSpace(p.Path)) { return false }
	if rule.ParentPath!="" && !strings.EqualFold(strings.TrimSpace(rule.ParentPath),strings.TrimSpace(parent.Path)) { return false }
	if rule.ParentName!="" && !strings.EqualFold(rule.ParentName,parent.Name) { return false }
	return true
}
