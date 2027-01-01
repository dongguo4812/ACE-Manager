package app

import (
 "fmt"
 "testing"

 "github.com/dongguo4812/ACE-Manager/internal/processwatch"
)

func TestMonitorEventSequenceIncrements(t *testing.T) {
 service := &Service{monitorStatus: ProcessMonitorStatus{}}
 service.monitorMu.Lock()
 first := service.appendMonitorEventLocked(processwatch.Event{Type:"start", ProcessID:10})
 second := service.appendMonitorEventLocked(processwatch.Event{Type:"stop", ProcessID:10})
 service.monitorMu.Unlock()
 if first.Sequence != 1 || second.Sequence != 2 {
  t.Fatalf("event sequences = %d, %d; want 1, 2", first.Sequence, second.Sequence)
 }
 if service.monitorStatus.Sequence != 2 {
  t.Fatalf("status sequence = %d, want 2", service.monitorStatus.Sequence)
 }
 if first.Event == nil || first.Event.ProcessID != 10 {
  t.Fatalf("first update event = %#v, want PID 10", first.Event)
 }
}

func TestTFTPrioritySyncOnlyRunsForRelevantProcesses(t *testing.T) {
 relevant := []string{"TFTTencentClient-Win64-Shipping.exe", "TFTTencentClient.exe", "League of Legends.exe", "LeagueClient.exe"}
 for _, name := range relevant {
  if !isTFTPriorityTriggerProcess(name) {
   t.Errorf("%q should trigger TFT priority synchronization", name)
  }
 }
 irrelevant := []string{"RiotClientServices.exe", "RiotClientUx.exe", "LeagueClientUx.exe", "SGuard64.exe", "unrelated.exe"}
 for _, name := range irrelevant {
  if isTFTPriorityTriggerProcess(name) {
   t.Errorf("%q should not trigger TFT priority synchronization", name)
  }
 }
 if !isTFTPriorityTriggerProcess("leagueclient.exe") {
  t.Fatal("process-name matching should be case-insensitive")
 }
}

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
