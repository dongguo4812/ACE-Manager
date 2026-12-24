//go:build windows

package processwatch

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"strings"
	"syscall"
)

const noWindow = 0x08000000

const watcherScript = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$startId = 'ACEManager.ProcessStart'
$stopId = 'ACEManager.ProcessStop'
$cache = @{}
$stopFile = $env:ACE_MANAGER_STOP_FILE
Register-WmiEvent -Query 'SELECT * FROM Win32_ProcessStartTrace' -SourceIdentifier $startId | Out-Null
Register-WmiEvent -Query 'SELECT * FROM Win32_ProcessStopTrace' -SourceIdentifier $stopId | Out-Null
[pscustomobject]@{ type = 'ready'; processName = 'ACE-WMI'; processId = [uint32]$PID; parentProcessId = [uint32]0; executablePath = ''; timestamp = [DateTime]::UtcNow.ToString('o') } | ConvertTo-Json -Compress | ForEach-Object { [Console]::Out.WriteLine($_) }
[Console]::Out.Flush()
# Capture a point-in-time baseline after subscriptions are registered. These records are snapshots, not process-start events.
$targetNames = @('RiotClientServices.exe','RiotClientUx.exe','LeagueClient.exe','LeagueClientUx.exe','League of Legends.exe','SGuard64.exe','SGuardSvc64.exe')
try {
  $current = Get-CimInstance Win32_Process -ErrorAction Stop | Where-Object { $targetNames -contains $_.Name }
  foreach ($proc in $current) {
    $parentName = ''
    $parentPath = ''
    try {
      $parentProc = Get-CimInstance Win32_Process -Filter ('ProcessId = ' + [uint32]$proc.ParentProcessId) -ErrorAction Stop
      if ($parentProc.Name) { $parentName = [string]$parentProc.Name }
      if ($parentProc.ExecutablePath) { $parentPath = [string]$parentProc.ExecutablePath }
    } catch {}
    $record = [pscustomobject]@{
      type = 'snapshot'
      processName = [string]$proc.Name
      processId = [uint32]$proc.ProcessId
      parentProcessId = [uint32]$proc.ParentProcessId
      parentProcessName = $parentName
      parentExecutablePath = $parentPath
      executablePath = [string]$proc.ExecutablePath
      timestamp = [DateTime]::UtcNow.ToString('o')
    }
    [Console]::Out.WriteLine(($record | ConvertTo-Json -Compress))
  }
  [Console]::Out.Flush()
} catch {
  [pscustomobject]@{ type = 'diagnostic'; processName = 'ACE-WMI'; processId = [uint32]$PID; parentProcessId = [uint32]0; executablePath = ''; detail = ('初始进程快照读取失败: ' + $_.Exception.Message); timestamp = [DateTime]::UtcNow.ToString('o') } | ConvertTo-Json -Compress | ForEach-Object { [Console]::Out.WriteLine($_) }
  [Console]::Out.Flush()
}
try {
  while ($true) {
    if (Test-Path -LiteralPath $stopFile) { break }
    $evt = Wait-Event -Timeout 1
    if ($null -eq $evt) { continue }
    try {
      $data = $evt.SourceEventArgs.NewEvent
      $name = [string]$data.ProcessName
      if ($name -match '^(RiotClientServices|RiotClientUx|LeagueClient|LeagueClientUx|SGuard64|SGuardSvc64|League of Legends)[.]exe$') {
        $pidValue = [uint32]$data.ProcessID
        $kind = if ($evt.SourceIdentifier -eq $startId) { 'start' } else { 'stop' }
        $path = ''
        $parentPid = [uint32]$data.ParentProcessID
        $parentName = ''
        $parentPath = ''
        if ($kind -eq 'start') {
          try {
            $proc = Get-CimInstance Win32_Process -Filter ('ProcessId = ' + $pidValue) -ErrorAction Stop
            if ($proc.ExecutablePath) { $path = [string]$proc.ExecutablePath }
          } catch {}
          try {
            $parentProc = Get-CimInstance Win32_Process -Filter ('ProcessId = ' + $parentPid) -ErrorAction Stop
            if ($parentProc.Name) { $parentName = [string]$parentProc.Name }
            if ($parentProc.ExecutablePath) { $parentPath = [string]$parentProc.ExecutablePath }
          } catch {}
          $cache[$pidValue] = @{ Path = $path; ParentPID = $parentPid; ParentName = $parentName; ParentPath = $parentPath; ProcessName = $name }
        } elseif ($cache.ContainsKey($pidValue) -and $cache[$pidValue].ProcessName -eq $name) {
          $cached = $cache[$pidValue]
          $path = [string]$cached.Path
          $parentPid = [uint32]$cached.ParentPID
          $parentName = [string]$cached.ParentName
          $parentPath = [string]$cached.ParentPath
          $cache.Remove($pidValue)
        }
        $record = [pscustomobject]@{
          type = $kind
          processName = $name
          processId = $pidValue
          parentProcessId = $parentPid
          parentProcessName = $parentName
          parentExecutablePath = $parentPath
          executablePath = $path
          timestamp = [DateTime]::UtcNow.ToString('o')
        }
        [Console]::Out.WriteLine(($record | ConvertTo-Json -Compress))
        [Console]::Out.Flush()
      }
    } finally {
      Remove-Event -EventIdentifier $evt.EventIdentifier -ErrorAction SilentlyContinue
    }
  }
} finally {
  Unregister-Event -SourceIdentifier $startId -ErrorAction SilentlyContinue
  Unregister-Event -SourceIdentifier $stopId -ErrorAction SilentlyContinue
  Get-Event -ErrorAction SilentlyContinue | Remove-Event -ErrorAction SilentlyContinue
}
`

func startPlatformMonitor(ctx context.Context, onEvent func(Event), onError func(error)) (func(), error) {
	encoded, err := encodePowerShell(watcherScript)
	if err != nil { return nil, fmt.Errorf("编码 WMI 监听脚本失败: %w", err) }
	stopHandle, err := os.CreateTemp("", "ace-manager-wmi-stop-*.flag")
	if err != nil { return nil, fmt.Errorf("创建监听停止标记失败: %w", err) }
	stopPath := filepath.Clean(stopHandle.Name())
	if err := stopHandle.Close(); err != nil { _ = os.Remove(stopPath); return nil, fmt.Errorf("关闭监听停止标记失败: %w", err) }
	if err := os.Remove(stopPath); err != nil { return nil, fmt.Errorf("初始化监听停止标记失败: %w", err) }
	cmd := exec.Command("powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded)
	cmd.Env = append(os.Environ(), "ACE_MANAGER_STOP_FILE="+stopPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noWindow}
	stdout, err := cmd.StdoutPipe()
	if err != nil { return nil, fmt.Errorf("创建进程监听输出管道失败: %w", err) }
	stderr, err := cmd.StderrPipe()
	if err != nil { return nil, fmt.Errorf("创建进程监听错误管道失败: %w", err) }
	if err := cmd.Start(); err != nil { return nil, fmt.Errorf("启动隐藏的 WMI 监听进程失败: %w", err) }

	done := make(chan struct{})
	stderrDone := make(chan struct{})
	var stderrText string
	go func() {
		defer close(stderrDone)
		data, _ := io.ReadAll(stderr)
		stderrText = strings.TrimSpace(string(data))
	}()
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 4096), 1024*1024)
		for scanner.Scan() {
			event, parseErr := ParseEvent(scanner.Text())
			if parseErr != nil {
				if onError != nil { onError(parseErr) }
				continue
			}
			if onEvent != nil { onEvent(event) }
		}
		waitErr := cmd.Wait()
		<-stderrDone
		if ctx.Err() == nil && onError != nil {
			var details []string
			if scanErr := scanner.Err(); scanErr != nil { details = append(details, fmt.Sprintf("读取 WMI 事件失败: %v", scanErr)) }
			if waitErr != nil { details = append(details, fmt.Sprintf("WMI 监听器退出: %v", waitErr)) }
			if stderrText != "" { details = append(details, "PowerShell 错误输出: "+stderrText) }
			if len(details) == 0 { details = append(details, "WMI 监听器意外结束") }
			onError(fmt.Errorf("%s", strings.Join(details, "；")))
		}
	}()
	return func() {
		_ = os.WriteFile(stopPath, []byte("stop"), 0600)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		_ = os.Remove(stopPath)
	}, nil
}

func encodePowerShell(script string) (string, error) {
	units := []uint16{}
	for _, r := range script { units = append(units, []uint16{uint16(r)}...) }
	// PowerShell -EncodedCommand requires UTF-16LE.
	buf := make([]byte, len(units)*2)
	for i, unit := range units { binary.LittleEndian.PutUint16(buf[i*2:], unit) }
	return base64.StdEncoding.EncodeToString(buf), nil
}
