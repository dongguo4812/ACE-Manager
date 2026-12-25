package app

import (
 "fmt"
 "testing"

 "github.com/dongguo4812/ACE-Manager/internal/processwatch"
)

func TestAppendRecentMonitorEventKeepsNewestEvents(t *testing.T) {
 status := ProcessMonitorStatus{}
 for i := 0; i < maxMonitorEvents+25; i++ {
  appendRecentMonitorEvent(&status, processwatch.Event{ProcessID:uint32(i), ProcessName:fmt.Sprintf("process-%d.exe", i)})
 }
 if got := len(status.Events); got != maxMonitorEvents {
  t.Fatalf("retained event count = %d, want %d", got, maxMonitorEvents)
 }
 if got := status.Events[0].ProcessID; got != 25 {
  t.Fatalf("oldest retained event PID = %d, want 25", got)
 }
 if got := status.Events[len(status.Events)-1].ProcessID; got != maxMonitorEvents+24 {
  t.Fatalf("newest retained event PID = %d, want %d", got, maxMonitorEvents+24)
 }
}
