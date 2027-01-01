package processguard

import (
	"context"
	"testing"
)

func TestProcessNameFilter(t *testing.T) {
	filter := processNameFilter([]string{" SGuard64.exe ", "LolAlCoach.exe", ""})
	if !matchesProcessName(filter, "sguard64.exe") {
		t.Fatal("filter should match executable names case-insensitively")
	}
	if !matchesProcessName(filter, "LolAlCoach.exe") {
		t.Fatal("filter should match configured executable names")
	}
	if matchesProcessName(filter, "not-configured.exe") {
		t.Fatal("filter should reject names that are not configured")
	}
	if !matchesProcessName(nil, "any.exe") {
		t.Fatal("nil filter should preserve full-scan behavior")
	}
	if matchesProcessName(processNameFilter([]string{}), "any.exe") {
		t.Fatal("empty configured filter should match no processes")
	}
}

func TestProtectedCoreProcesses(t *testing.T) {
	for _,name:=range []string{"LeagueClient.exe","LeagueClientUx.exe","League of Legends.exe","RiotClientServices.exe","TFTTencentClient.exe","TFTTencentClient-Win64-Shipping.exe","SGuard64.exe","SGuardSvc64.exe"} {
		if !IsProtected(name) { t.Errorf("%s should be protected",name) }
	}
	if IsProtected("LolAlCoach.exe") { t.Fatal("ordinary optional client should remain configurable") }
}

func TestMatchRequiresExactImagePathOnly(t *testing.T) {
	rule := Rule{Name: "LolAlCoach.exe", Path: `D:\Games\LolAlCoach.exe`, ParentName: "OldParent.exe", ParentPath: `D:\Old\Parent.exe`}
	p := Process{Name: "LolAlCoach.exe", Path: `D:\Games\LolAlCoach.exe`}
	if !Match(rule, p, Process{}) { t.Fatal("matching image path must not require parent information") }
	parent := Process{Name: "OtherParent.exe", Path: `C:\Other\Parent.exe`}
	if !Match(rule, p, parent) { t.Fatal("parent identity must not affect image-path matching") }
	p.Path = `C:\Other\LolAlCoach.exe`
	if Match(rule, p, parent) { t.Fatal("same name with a different image path must not match") }
}

func TestMatchDoesNotDependOnRuntimePIDsOrCreationTimes(t *testing.T) {
	// A persisted rule identifies executable images, not process instances.
	// Windows may assign different PIDs (including parent PIDs) after reboot.
	rule := Rule{
		Name:       "LolAlCoach.exe",
		Path:       `D:\Games\LolAlCoach.exe`,
		ParentName: "LeagueClient.exe",
		ParentPath: `D:\Riot\LeagueClient.exe`,
	}
	first := Process{
		PID: 1200, ParentPID: 800, CreationTime: 100,
		Name: rule.Name, Path: rule.Path,
	}
	firstParent := Process{PID: 800, Name: rule.ParentName, Path: rule.ParentPath}
	second := Process{
		PID: 9876, ParentPID: 5432, CreationTime: 999999,
		Name: rule.Name, Path: rule.Path,
	}

	if !Match(rule, first, firstParent) {
		t.Fatal("initial process image should match")
	}
	if !Match(rule, second, Process{}) {
		t.Fatal("same executable image must match after PID, parent PID, and creation-time changes")
	}
}


func TestGuardStopWaitsForWatcherBeforeRestart(t *testing.T) {
	guard := &Guard{}
	started := make(chan struct{})
	stopped := make(chan struct{})
	watcher := func(ctx context.Context, _ []Rule, _ func(Process)) error {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil
	}
	if err := guard.Start(context.Background(), []Rule{{Name: "target.exe", Path: `C:\\target.exe`}}, watcher, nil); err != nil {
		t.Fatal(err)
	}
	<-started
	guard.Stop()
	select {
	case <-stopped:
	default:
		t.Fatal("Stop returned before the watcher exited")
	}
	if err := guard.Start(context.Background(), []Rule{{Name: "target.exe", Path: `C:\\target.exe`}}, func(context.Context, []Rule, func(Process)) error { return nil }, nil); err != nil {
		t.Fatalf("restart after Stop should succeed: %v", err)
	}
	guard.Stop()
}
