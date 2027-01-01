package processguard

import (
	"context"
	"fmt"
	"path/filepath"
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
	EventType string `json:"eventType,omitempty"`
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

// processPathFilter builds a case-insensitive full-image-path filter.
// A nil result means no filtering; a non-nil empty map matches no process.
func processPathFilter(paths []string) map[string]struct{} {
	if paths == nil {
		return nil
	}
	filter := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		path = strings.ToLower(filepath.Clean(strings.TrimSpace(path)))
		if path != "" && path != "." {
			filter[path] = struct{}{}
		}
	}
	return filter
}

func matchesProcessPath(filter map[string]struct{}, path string) bool {
	if filter == nil {
		return true
	}
	path = strings.ToLower(filepath.Clean(strings.TrimSpace(path)))
	if path == "" || path == "." {
		return false
	}
	_, ok := filter[path]
	return ok
}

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
	cancel, done := g.cancel, g.done
	g.mu.Unlock()

	if cancel == nil {
		return
	}
	cancel()
	if done != nil {
		<-done
	}

	// Keep the guard marked as running until the watcher has fully exited.
	// Otherwise an immediate restart can race the elevated helper stop request
	// and be rejected as an already-running WMI listener.
	g.mu.Lock()
	if g.done == done {
		g.cancel = nil
		g.done = nil
	}
	g.mu.Unlock()
}

func NormalizeRule(p Process, _ Process) (Rule,error) {
	name:=strings.TrimSpace(p.Name)
	path:=strings.TrimSpace(p.Path)
	if p.PID==0 || name=="" || path=="" { return Rule{},fmt.Errorf("进程缺少 PID、名称或完整映像路径，不能加入拦截列表") }
	if IsProtected(name) { return Rule{},fmt.Errorf("%s 属于受保护的 LOL/TFT/ACE 核心进程，禁止加入拦截列表",name) }
	return Rule{Name:name,Path:path,AddedAt:time.Now().UTC().Format(time.RFC3339Nano)},nil
}

func IsProtected(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "sguard64.exe","sguardsvc64.exe","leagueclient.exe","leagueclientux.exe","league of legends.exe","riotclientservices.exe","riotclientux.exe","tfttencentclient.exe","tfttencentclient-win64-shipping.exe":
		return true
	default:return false
	}
}

// isDifferentProcessInstance reports whether a PID currently identifies a
// different process than the instance cached for a WMI stop event. A zero
// creation time means the current instance could not be queried; the stop
// notification itself remains authoritative for the cached PID/name.
func isDifferentProcessInstance(cached Process, currentCreation uint64) bool {
	return currentCreation != 0 && currentCreation != cached.CreationTime
}

func Match(rule Rule,p Process,parent Process) bool {
	// A rule identifies only the executable image. Parent identity is descriptive
	// metadata and must never prevent an exact image-path match.
	return strings.EqualFold(filepath.Clean(strings.TrimSpace(rule.Path)), filepath.Clean(strings.TrimSpace(p.Path)))
}
