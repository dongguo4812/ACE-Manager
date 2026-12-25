//go:build windows

package monitor

import (
 "bufio"
 "encoding/json"
 "fmt"
 "os"
 "os/exec"
)

type ProcessStart struct {
 EventType string
 ProcessName string
 ProcessID uint32
 ParentProcessID uint32
 ExecutablePath string
 SessionID uint32
 Role string
 ObservedAt string
}

func Watch() error {
 cmd := exec.Command("powershell.exe", "-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", "scripts/diagnostics/watch-process.ps1")
 cmd.Stderr = os.Stderr
 stdout, err := cmd.StdoutPipe()
 if err != nil { return err }
 if err = cmd.Start(); err != nil { return err }
 scanner := bufio.NewScanner(stdout)
 scanner.Buffer(make([]byte, 4096), 1024*1024)
 for scanner.Scan() {
  var event ProcessStart
  if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
   fmt.Fprintf(os.Stderr, "invalid event: %v: %s\n", err, scanner.Text())
   continue
  }
  fmt.Printf("%s event=%s role=%s name=%s pid=%d parent=%d session=%d path=%s\n",
   event.ObservedAt, event.EventType, event.Role, event.ProcessName, event.ProcessID, event.ParentProcessID, event.SessionID, event.ExecutablePath)
 }
 waitErr := cmd.Wait()
 if err := scanner.Err(); err != nil { return err }
 return waitErr
}
