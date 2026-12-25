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
# Subscribe only to the seven process names displayed/managed by ACE Manager.
# Unfiltered trace subscriptions enqueue every process start/stop on the machine,
# while the consumer handles one event per second; that backlog grows without bound.
$targetNames = @('RiotClientServices.exe','RiotClientUx.exe','LeagueClient.exe','LeagueClientUx.exe','League of Legends.exe','SGuard64.exe','SGuardSvc64.exe')
$targetFilter = ($targetNames | ForEach-Object { "ProcessName = '$_'" }) -join ' OR '
$processFilter = ($targetNames | ForEach-Object { "Name = '$_'" }) -join ' OR '
Register-WmiEvent -Query ('SELECT * FROM Win32_ProcessStartTrace WHERE ' + $targetFilter) -SourceIdentifier $startId | Out-Null
Register-WmiEvent -Query ('SELECT * FROM Win32_ProcessStopTrace WHERE ' + $targetFilter) -SourceIdentifier $stopId | Out-Null
[pscustomobject]@{ type = 'ready'; processName = 'ACE-WMI'; processId = [uint32]$PID; parentProcessId = [uint32]0; executablePath = ''; timestamp = [DateTime]::UtcNow.ToString('o') } | ConvertTo-Json -Compress | ForEach-Object { [Console]::Out.WriteLine($_) }
[Console]::Out.Flush()
# Capture a point-in-time baseline after subscriptions are registered. These records are snapshots, not process-start events.
try {
  $current = Get-CimInstance -ClassName Win32_Process -Filter $processFilter -ErrorAction Stop
  foreach ($proc in $current) {
    $parentName = ''
    $parentPath = ''
    try {
      $parentProc = Get-CimInstance Win32_Process -Filter ('ProcessId = ' + [uint32]$proc.ParentProcessId) -ErrorAction Stop
      if ($parentProc.Name) { $parentName = [string]$parentProc.Name }
      if ($parentProc.ExecutablePath) { $parentPath = [string]$parentProc.ExecutablePath }
    } catch {}
    $cache[[uint32]$proc.ProcessId] = @{ Path = [string]$proc.ExecutablePath; ParentPID = [uint32]$proc.ParentProcessId; ParentName = $parentName; ParentPath = $parentPath; ProcessName = [string]$proc.Name }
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
$nextReconcile = [DateTime]::UtcNow.AddSeconds(5)
$reconcileErrorReported = $false
try {
  while ($true) {
    if (Test-Path -LiteralPath $stopFile) { break }
    $evt = Wait-Event -Timeout 1
    if ($null -ne $evt) {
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
          $shouldEmit = $true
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
          } else {
            # A reconciliation pass may already have emitted the stop event.
            $shouldEmit = $false
          }
          if ($shouldEmit) {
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
        }
      } finally {
        Remove-Event -EventIdentifier $evt.EventIdentifier -ErrorAction SilentlyContinue
      }
    }

    # WMI stop notifications are the primary source. Reconcile against a live
    # process snapshot every five seconds so a missed notification cannot leave
    # an exited PID in the UI forever.
    if ([DateTime]::UtcNow -ge $nextReconcile) {
      $nextReconcile = [DateTime]::UtcNow.AddSeconds(5)
      try {
        $filter = "Name='RiotClientServices.exe' OR Name='RiotClientUx.exe' OR Name='LeagueClient.exe' OR Name='LeagueClientUx.exe' OR Name='League of Legends.exe' OR Name='SGuard64.exe' OR Name='SGuardSvc64.exe'"
        $current = Get-CimInstance -ClassName Win32_Process -Filter $filter -ErrorAction Stop
        $seen = @{}
        foreach ($proc in $current) {
          $pidValue = [uint32]$proc.ProcessId
          $seen[[string]$pidValue] = $true
          if (-not $cache.ContainsKey($pidValue) -or $cache[$pidValue].ProcessName -ne [string]$proc.Name) {
            $parentName = ''
            $parentPath = ''
            $parentPid = [uint32]$proc.ParentProcessId
            try {
              $parentProc = Get-CimInstance Win32_Process -Filter ('ProcessId = ' + $parentPid) -ErrorAction Stop
              if ($parentProc.Name) { $parentName = [string]$parentProc.Name }
              if ($parentProc.ExecutablePath) { $parentPath = [string]$parentProc.ExecutablePath }
            } catch {}
            $cache[$pidValue] = @{ Path = [string]$proc.ExecutablePath; ParentPID = $parentPid; ParentName = $parentName; ParentPath = $parentPath; ProcessName = [string]$proc.Name }
            $record = [pscustomobject]@{
              type = 'snapshot'
              processName = [string]$proc.Name
              processId = $pidValue
              parentProcessId = $parentPid
              parentProcessName = $parentName
              parentExecutablePath = $parentPath
              executablePath = [string]$proc.ExecutablePath
              timestamp = [DateTime]::UtcNow.ToString('o')
            }
            [Console]::Out.WriteLine(($record | ConvertTo-Json -Compress))
          } elseif (-not $cache[$pidValue].Path -and $proc.ExecutablePath) {
            $cache[$pidValue].Path = [string]$proc.ExecutablePath
          }
        }
        foreach ($key in @($cache.Keys)) {
          $pidValue = [uint32]$key
          if (-not $seen.ContainsKey([string]$pidValue)) {
            $cached = $cache[$pidValue]
            $record = [pscustomobject]@{
              type = 'stop'
              processName = [string]$cached.ProcessName
              processId = $pidValue
              parentProcessId = [uint32]$cached.ParentPID
              parentProcessName = [string]$cached.ParentName
              parentExecutablePath = [string]$cached.ParentPath
              executablePath = [string]$cached.Path
              timestamp = [DateTime]::UtcNow.ToString('o')
            }
            [Console]::Out.WriteLine(($record | ConvertTo-Json -Compress))
            $cache.Remove($pidValue)
          }
        }
        [Console]::Out.Flush()
        $reconcileErrorReported = $false
      } catch {
        if (-not $reconcileErrorReported) {
          $record = [pscustomobject]@{ type = 'diagnostic'; processName = 'ACE-WMI'; processId = [uint32]$PID; parentProcessId = [uint32]0; executablePath = ''; detail = ('进程快照校准失败: ' + $_.Exception.Message); timestamp = [DateTime]::UtcNow.ToString('o') }
          [Console]::Out.WriteLine(($record | ConvertTo-Json -Compress))
          [Console]::Out.Flush()
          $reconcileErrorReported = $true
        }
      }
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
