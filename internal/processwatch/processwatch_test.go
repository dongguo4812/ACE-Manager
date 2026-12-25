package processwatch

import "testing"

func TestParseEvent(t *testing.T) {
	line := `{"type":"start","processName":"LeagueClient.exe","processId":1234,"parentProcessId":567,"parentProcessName":"RiotClientServices.exe","parentExecutablePath":"C:\\\\Riot\\\\RiotClientServices.exe","executablePath":"D:\\Riot Games\\LeagueClient.exe","timestamp":"2026-12-24T10:00:00Z"}`
	event, err := ParseEvent(line)
	if err != nil { t.Fatalf("ParseEvent() error = %v", err) }
	if event.ProcessID != 1234 || event.ParentProcessID != 567 || event.ParentProcessName != "RiotClientServices.exe" || event.ParentExecutablePath == "" || event.Type != "start" { t.Fatalf("unexpected event: %+v", event) }
}

func TestParseSnapshotEvent(t *testing.T) {
	line := `{"type":"snapshot","processName":"SGuard64.exe","processId":321,"parentProcessId":100,"parentProcessName":"services.exe","executablePath":"D:\\Games\\SGuard64.exe","timestamp":"2026-12-24T10:00:00Z"}`
	event, err := ParseEvent(line)
	if err != nil { t.Fatalf("ParseEvent() error = %v", err) }
	if event.Type != "snapshot" || event.ProcessName != "SGuard64.exe" || event.ProcessID != 321 { t.Fatalf("unexpected snapshot event: %+v", event) }
}

func TestParseEventRejectsInvalidInput(t *testing.T) {
	cases := []string{
		`{"type":"unknown","processName":"LeagueClient.exe","processId":1,"timestamp":"2026-12-24T10:00:00Z"}`,
		`{"type":"start","processName":"","processId":1,"timestamp":"2026-12-24T10:00:00Z"}`,
		`{"type":"start","processName":"LeagueClient.exe","processId":0,"timestamp":"2026-12-24T10:00:00Z"}`,
		`{"type":"start","processName":"LeagueClient.exe","processId":1,"timestamp":"not-a-time"}`,
	}
	for _, input := range cases { if _, err := ParseEvent(input); err == nil { t.Errorf("expected invalid event to fail: %s", input) } }
}

func TestParseDiagnosticEvent(t *testing.T) {
 line:=`{"type":"diagnostic","processName":"ACE-WMI","processId":99,"detail":"initial snapshot unavailable","timestamp":"2026-12-24T10:00:00Z"}`
 event,err:=ParseEvent(line)
 if err!=nil{t.Fatalf("ParseEvent() error = %v",err)}
 if event.Type!="diagnostic"||event.Detail==""{t.Fatalf("unexpected diagnostic event: %+v",event)}
}
