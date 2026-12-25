package processwatch

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type Event struct {
	Type string `json:"type"`
	ProcessName string `json:"processName"`
	ProcessID uint32 `json:"processId"`
	ParentProcessID uint32 `json:"parentProcessId"`
	ParentProcessName string `json:"parentProcessName"`
	ParentExecutablePath string `json:"parentExecutablePath"`
	ExecutablePath string `json:"executablePath"`
	Timestamp string `json:"timestamp"`
	Detail string `json:"detail,omitempty"`
}

type Monitor struct {
	cancel context.CancelFunc
	done chan struct{}
}

func Start(parent context.Context, onEvent func(Event), onError func(error)) (*Monitor, error) {
	ctx, cancel := context.WithCancel(parent)
	stop, err := startPlatformMonitor(ctx, onEvent, onError)
	if err != nil {
		cancel()
		return nil, err
	}
	m := &Monitor{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(m.done)
		<-ctx.Done()
		stop()
	}()
	return m, nil
}

func (m *Monitor) Stop() {
	if m == nil { return }
	m.cancel()
	<-m.done
}

func ParseEvent(line string) (Event, error) {
	var event Event
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &event); err != nil {
		return Event{}, fmt.Errorf("解析进程事件失败: %w", err)
	}
	switch event.Type {
	case "start", "stop", "ready", "snapshot", "diagnostic":
	default:
		return Event{}, fmt.Errorf("未知进程事件类型: %s", event.Type)
	}
	if event.ProcessID == 0 || strings.TrimSpace(event.ProcessName) == "" {
		return Event{}, fmt.Errorf("进程事件缺少必要标识")
	}
	if _, err := time.Parse(time.RFC3339Nano, event.Timestamp); err != nil {
		return Event{}, fmt.Errorf("进程事件时间格式无效: %w", err)
	}
	return event, nil
}
