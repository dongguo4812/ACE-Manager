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
