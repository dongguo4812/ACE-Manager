package processguard

import "testing"

func TestProtectedCoreProcesses(t *testing.T) {
	for _,name:=range []string{"LeagueClient.exe","LeagueClientUx.exe","League of Legends.exe","RiotClientServices.exe","TFTTencentClient.exe","TFTTencentClient-Win64-Shipping.exe","SGuard64.exe","SGuardSvc64.exe"} {
		if !IsProtected(name) { t.Errorf("%s should be protected",name) }
	}
	if IsProtected("LolAlCoach.exe") { t.Fatal("ordinary optional client should remain configurable") }
}

func TestMatchRequiresExactImageAndParent(t *testing.T) {
	rule:=Rule{Name:"LolAlCoach.exe",Path:`D:\Games\LolAlCoach.exe`,ParentName:"LeagueClient.exe",ParentPath:`D:\Riot\LeagueClient.exe`}
	p:=Process{Name:"LolAlCoach.exe",Path:`D:\Games\LolAlCoach.exe`}
	parent:=Process{Name:"LeagueClient.exe",Path:`D:\Riot\LeagueClient.exe`}
	if !Match(rule,p,parent) { t.Fatal("exact process and parent should match") }
	p.Path=`C:\Other\LolAlCoach.exe`
	if Match(rule,p,parent) { t.Fatal("same name with a different image path must not match") }
	p.Path=rule.Path
	parent.Path=`C:\Other\LeagueClient.exe`
	if Match(rule,p,parent) { t.Fatal("different parent image must not match") }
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
	secondParent := Process{PID: 5432, Name: rule.ParentName, Path: rule.ParentPath}

	if !Match(rule, first, firstParent) {
		t.Fatal("initial process image should match")
	}
	if !Match(rule, second, secondParent) {
		t.Fatal("same executable images must match after PID and creation-time changes")
	}
}
