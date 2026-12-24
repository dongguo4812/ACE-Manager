//go:build windows

package processwatch

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
)

const noWindow = 0x08000000

const watcherScript = `
$ErrorActionPreference = 'Stop'
$startId = 'ACEManager.ProcessStart'
$stopId = 'ACEManager.ProcessStop'
$cache = @{}
Register-WmiEvent -Query 'SELECT * FROM Win32_ProcessStartTrace' -SourceIdentifier $startId | Out-Null
Register-WmiEvent -Query 'SELECT * FROM Win32_ProcessStopTrace' -SourceIdentifier $stopId | Out-Null
try {
  while ($true) {
    $evt = Wait-Event -Timeout 1
    if ($null -eq $evt) { continue }
    try {
      $data = $evt.SourceEventArgs.NewEvent
      $name = [string]$data.ProcessName
      if ($name -match '^(RiotClientServices|RiotClientUx|LeagueClient|LeagueClientUx|SGuard64|SGuardSvc64)[.]exe$') {
        $pidValue = [uint32]$data.ProcessID
        $kind = if ($evt.SourceIdentifier -eq $startId) { 'start' } else { 'stop' }
        $path = ''
        if ($kind -eq 'start') {
          try {
            $proc = Get-CimInstance Win32_Process -Filter ('ProcessId = ' + $pidValue) -ErrorAction Stop
            if ($proc.ExecutablePath) { $path = [string]$proc.ExecutablePath }
          } catch {}
          if ($path) { $cache[$pidValue] = @{ Path = $path; ParentPID = [uint32]$data.ParentProcessID } }
        } elseif ($cache.ContainsKey($pidValue)) {
          $cached = $cache[$pidValue]
          $path = [string]$cached.Path
          $parentPid = [uint32]$cached.ParentPID
          $cache.Remove($pidValue)
        }
        if ($kind -eq 'start') { $parentPid = [uint32]$data.ParentProcessID }
        $record = [pscustomobject]@{
          type = $kind
          processName = $name
          processId = $pidValue
          parentProcessId = $parentPid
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
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noWindow}
	stdout, err := cmd.StdoutPipe()
	if err != nil { return nil, fmt.Errorf("创建进程监听输出管道失败: %w", err) }
	stderr, err := cmd.StderrPipe()
	if err != nil { return nil, fmt.Errorf("创建进程监听错误管道失败: %w", err) }
	if err := cmd.Start(); err != nil { return nil, fmt.Errorf("启动隐藏的 WMI 监听进程失败: %w", err) }

	done := make(chan struct{})
	go func() {
		defer close(done)
		go func() {
			data, _ := io.ReadAll(stderr)
			if len(data) > 0 && ctx.Err() == nil && onError != nil {
				onError(fmt.Errorf("WMI 监听器输出错误: %s", strings.TrimSpace(string(data))))
			}
		}()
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
		if ctx.Err() == nil && onError != nil {
			if scanErr := scanner.Err(); scanErr != nil { onError(fmt.Errorf("读取 WMI 事件失败: %w", scanErr)) } else if waitErr != nil { onError(fmt.Errorf("WMI 监听器退出: %w", waitErr)) } else { onError(fmt.Errorf("WMI 监听器意外结束")) }
		}
	}()
	return func() {
		_ = cmd.Process.Kill()
		<-done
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
