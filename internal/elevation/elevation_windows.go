//go:build windows

package elevation

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/dongguo4812/ACE-Manager/internal/priority"
	"github.com/dongguo4812/ACE-Manager/internal/processguard"
	"github.com/dongguo4812/ACE-Manager/internal/processwatch"
)

const helperArgument = "--ace-elevated-helper"

type request struct {
	Command          string `json:"command"`
	PID              uint32 `json:"pid,omitempty"`
	CreationTime     uint64 `json:"creationTime,omitempty"`
	PriorityClass    uint32 `json:"priorityClass,omitempty"`
	Path             string `json:"path,omitempty"`
	Rules            []processguard.Rule `json:"rules,omitempty"`
}

type response struct {
	OK     bool                 `json:"ok"`
	Running bool `json:"running,omitempty"`
	Error  string               `json:"error,omitempty"`
	Events []processwatch.Event `json:"events,omitempty"`
	Priority *priority.PriorityState `json:"priority,omitempty"`
	GuardEvents []processguard.Process `json:"guardEvents,omitempty"`
	GuardDiagnostics []string `json:"guardDiagnostics,omitempty"`
	GuardError string `json:"guardError,omitempty"`
}

type connection struct {
	conn net.Conn
	enc  *json.Encoder
	dec  *json.Decoder
	mu   sync.Mutex
}
type helperEvent struct {
	Type string
	Events []processwatch.Event
	GuardEvents []processguard.Process
	GuardDiagnostics []string
	GuardError string
}
type eventHandlers struct {
	process func(processwatch.Event)
	guardProcess func(processguard.Process)
	diagnostic func(string)
	monitorError func(error)
	guardError func(error)
}
var eventSubscribers = struct {
	mu sync.RWMutex
	next uint64
	items map[uint64]eventHandlers
}{items: make(map[uint64]eventHandlers)}
var shared struct {
	mu sync.Mutex
	c  *connection
}

type shellExecuteInfo struct {
	cbSize       uint32
	fMask        uint32
	hwnd         uintptr
	lpVerb       *uint16
	lpFile       *uint16
	lpParameters *uint16
	lpDirectory  *uint16
	nShow        int32
	hInstApp     uintptr
	lpIDList     uintptr
	lpClass      *uint16
	hkeyClass    uintptr
	dwHotKey     uint32
	hIcon        uintptr
	hProcess     uintptr
}

var (
	shell32             = syscall.NewLazyDLL("shell32.dll")
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	procShellExecuteExW = shell32.NewProc("ShellExecuteExW")
	procCloseHandle     = kernel32.NewProc("CloseHandle")
)

func IsHelperMode() bool {
	for _, arg := range os.Args[1:] {
		if arg == helperArgument {
			return true
		}
	}
	return false
}

// RunHelperMode 是独立管理员辅助进程入口，不创建桌面窗口。
func RunHelperMode() error {
	address := argumentValue("--ace-helper-address=")
	token := argumentValue("--ace-helper-token=")
	if address == "" || token == "" {
		return fmt.Errorf("管理员辅助进程启动参数不完整")
	}
	var conn net.Conn
	var err error
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		conn, err = net.DialTimeout("tcp", address, time.Second)
		if err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		return fmt.Errorf("连接 ACE Manager 主进程失败: %w", err)
	}
	defer conn.Close()
	if _, err = fmt.Fprintln(conn, token); err != nil { return err }
	eventAddress := argumentValue("--ace-helper-event-address=")
	eventToken := argumentValue("--ace-helper-event-token=")
	if eventAddress == "" || eventToken == "" { return fmt.Errorf("管理员辅助事件通道启动参数不完整") }
	var eventConn net.Conn
	eventDeadline := time.Now().Add(5*time.Minute)
	for time.Now().Before(eventDeadline) {
		eventConn, err = net.DialTimeout("tcp", eventAddress, time.Second)
		if err == nil { break }
		time.Sleep(200*time.Millisecond)
	}
	if err != nil { return fmt.Errorf("连接管理员辅助事件通道失败: %w",err) }
	defer eventConn.Close()
	if _, err = fmt.Fprintln(eventConn,eventToken); err != nil { return err }
	return serveHelper(conn,eventConn)
}

func argumentValue(prefix string) string {
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, prefix) {
			return strings.TrimPrefix(arg, prefix)
		}
	}
	return ""
}

type luid struct { LowPart uint32; HighPart int32 }
type luidAndAttributes struct { Luid luid; Attributes uint32 }
type tokenPrivileges struct { PrivilegeCount uint32; Privileges [1]luidAndAttributes }

// enableDebugPrivilege 仅在受限的优先级操作中启用 SeDebugPrivilege。
// 管理员令牌默认未必启用该特权；即使 UAC 已授权，OpenProcess 仍可能因此返回 Access Denied。
func enableDebugPrivilege() error {
 advapi32 := syscall.NewLazyDLL("advapi32.dll")
 kernel32 := syscall.NewLazyDLL("kernel32.dll")
 openToken := advapi32.NewProc("OpenProcessToken")
 getTokenInfo := advapi32.NewProc("GetTokenInformation")
 lookupPrivilege := advapi32.NewProc("LookupPrivilegeValueW")
 adjustPrivileges := advapi32.NewProc("AdjustTokenPrivileges")
 getCurrentProcess := kernel32.NewProc("GetCurrentProcess")
 closeHandle := kernel32.NewProc("CloseHandle")
 var token uintptr
 process, _, _ := getCurrentProcess.Call()
 ok, _, callErr := openToken.Call(process, 0x0008|0x0020, uintptr(unsafe.Pointer(&token)))
 if ok == 0 { return fmt.Errorf("打开管理员令牌失败: %w", callErr) }
 defer closeHandle.Call(token)
 var elevation uint32
 var returned uint32
 ok, _, callErr = getTokenInfo.Call(token, 20, uintptr(unsafe.Pointer(&elevation)), unsafe.Sizeof(elevation), uintptr(unsafe.Pointer(&returned)))
 if ok == 0 { return fmt.Errorf("检查管理员令牌失败: %w", callErr) }
 if elevation == 0 { return fmt.Errorf("管理员辅助进程未获得提升令牌；拒绝执行优先级修改") }
 name, _ := syscall.UTF16PtrFromString("SeDebugPrivilege")
 var privileges tokenPrivileges
 ok, _, callErr = lookupPrivilege.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&privileges.Privileges[0].Luid)))
 if ok == 0 { return fmt.Errorf("查询 SeDebugPrivilege 失败: %w", callErr) }
 privileges.PrivilegeCount = 1
 privileges.Privileges[0].Attributes = 0x00000002
 ok, _, callErr = adjustPrivileges.Call(token, 0, uintptr(unsafe.Pointer(&privileges)), 0, 0, 0)
 if ok == 0 { return fmt.Errorf("启用 SeDebugPrivilege 失败: %w", callErr) }
 if errno, ok := callErr.(syscall.Errno); ok && errno == 1300 {
  return fmt.Errorf("管理员令牌未分配 SeDebugPrivilege，无法访问目标进程")
 }
 return nil
}

const gameACERelativePath = `Game\AntiCheatExpert\SGuard\x64\SGuard64.exe`

// resolveGameACEExecutable 从实际 RiotClientServices.exe 及其父进程路径向上查找游戏根目录。
func resolveGameACEExecutable(riotPath, parentPath string) (string, error) {
	seeds := []string{riotPath, parentPath}
	for _, seed := range seeds {
		if strings.TrimSpace(seed) == "" { continue }
		current := filepath.Clean(seed)
		if filepath.Ext(current) != "" { current = filepath.Dir(current) }
		for depth := 0; depth < 8; depth++ {
			candidate := filepath.Join(current, filepath.FromSlash(gameACERelativePath))
			info, err := os.Stat(candidate)
			if err == nil && info.Mode().IsRegular() { return candidate, nil }
			parent := filepath.Dir(current)
			if parent == current { break }
			current = parent
		}
	}
	return "", fmt.Errorf("无法从 RiotClientServices.exe 或其父进程路径定位 %s；请确认 Riot 客户端位于游戏安装目录内，且游戏盘 ACE 文件存在", gameACERelativePath)
}

type startupInfoEx struct {
	StartupInfo syscall.StartupInfo
	AttributeList uintptr
}

type processInformation struct {
	Process uintptr
	Thread uintptr
	ProcessID uint32
	ThreadID uint32
}

// launchGameACE 使用 Windows Shell 桌面进程作为真实父进程创建游戏 ACE，
// 同时沿用管理员 Helper 的主令牌，避免 SGuard64.exe 被归入 ACE Manager 进程组。
func launchGameACE(executable string) error {
	info, err := os.Stat(executable)
	if err != nil { return fmt.Errorf("目标文件不可访问: %w", err) }
	if !info.Mode().IsRegular() { return fmt.Errorf("目标路径不是普通文件") }

	user32 := syscall.NewLazyDLL("user32.dll")
	getShellWindow := user32.NewProc("GetShellWindow")
	getWindowThreadProcessID := user32.NewProc("GetWindowThreadProcessId")
	shellWindow, _, _ := getShellWindow.Call()
	if shellWindow == 0 { return fmt.Errorf("无法获取 Windows 桌面 Shell 窗口") }
	var shellPID uint32
	if threadID, _, _ := getWindowThreadProcessID.Call(shellWindow, uintptr(unsafe.Pointer(&shellPID))); threadID == 0 || shellPID == 0 {
		return fmt.Errorf("无法获取 Windows 桌面 Shell 进程")
	}

	openProcess := kernel32.NewProc("OpenProcess")
	parentHandle, _, openErr := openProcess.Call(0x0080, 0, uintptr(shellPID)) // PROCESS_CREATE_PROCESS
	if parentHandle == 0 { return fmt.Errorf("打开 Windows 桌面 Shell 进程失败: %w", openErr) }
	defer procCloseHandle.Call(parentHandle)

	kernel := syscall.NewLazyDLL("kernel32.dll")
	initializeAttributes := kernel.NewProc("InitializeProcThreadAttributeList")
	updateAttribute := kernel.NewProc("UpdateProcThreadAttribute")
	deleteAttributes := kernel.NewProc("DeleteProcThreadAttributeList")
	var attributeSize uintptr
	initializeAttributes.Call(0, 1, 0, uintptr(unsafe.Pointer(&attributeSize)))
	if attributeSize == 0 { return fmt.Errorf("获取进程属性列表大小失败") }
	attributeBuffer := make([]byte, attributeSize)
	attributeList := uintptr(unsafe.Pointer(&attributeBuffer[0]))
	if ok, _, callErr := initializeAttributes.Call(attributeList, 1, 0, uintptr(unsafe.Pointer(&attributeSize))); ok == 0 {
		return fmt.Errorf("初始化进程属性列表失败: %w", callErr)
	}
	defer deleteAttributes.Call(attributeList)
	parentValue := parentHandle
	if ok, _, callErr := updateAttribute.Call(attributeList, 0, 0x00020000, uintptr(unsafe.Pointer(&parentValue)), unsafe.Sizeof(parentValue), 0, 0); ok == 0 {
		return fmt.Errorf("设置 ACE 独立父进程失败: %w", callErr)
	}

	currentProcess, _, _ := kernel.NewProc("GetCurrentProcess").Call()
	advapi := syscall.NewLazyDLL("advapi32.dll")
	openProcessToken := advapi.NewProc("OpenProcessToken")
	var token uintptr
	if ok, _, callErr := openProcessToken.Call(currentProcess, 0x0001|0x0002|0x0008|0x0020, uintptr(unsafe.Pointer(&token))); ok == 0 {
		return fmt.Errorf("读取管理员 Helper 令牌失败: %w", callErr)
	}
	defer procCloseHandle.Call(token)

	// CreateProcessAsUserW 要求调用方启用 SeIncreaseQuotaPrivilege。
	lookupPrivilege := advapi.NewProc("LookupPrivilegeValueW")
	adjustPrivileges := advapi.NewProc("AdjustTokenPrivileges")
	privilegeName, _ := syscall.UTF16PtrFromString("SeIncreaseQuotaPrivilege")
	var privileges tokenPrivileges
	if ok, _, callErr := lookupPrivilege.Call(0, uintptr(unsafe.Pointer(privilegeName)), uintptr(unsafe.Pointer(&privileges.Privileges[0].Luid))); ok == 0 {
		return fmt.Errorf("查询 SeIncreaseQuotaPrivilege 失败: %w", callErr)
	}
	privileges.PrivilegeCount = 1
	privileges.Privileges[0].Attributes = 0x00000002
	if ok, _, callErr := adjustPrivileges.Call(token, 0, uintptr(unsafe.Pointer(&privileges)), 0, 0, 0); ok == 0 {
		return fmt.Errorf("启用 SeIncreaseQuotaPrivilege 失败: %w", callErr)
	} else if errno, isErrno := callErr.(syscall.Errno); isErrno && errno == 1300 {
		return fmt.Errorf("管理员 Helper 令牌未分配 SeIncreaseQuotaPrivilege")
	}

	createProcessAsUser := advapi.NewProc("CreateProcessAsUserW")
	applicationName, err := syscall.UTF16PtrFromString(executable)
	if err != nil { return err }
	commandLine, err := syscall.UTF16FromString(syscall.EscapeArg(executable))
	if err != nil { return err }
	workingDirectory, err := syscall.UTF16PtrFromString(filepath.Dir(executable))
	if err != nil { return err }
	startup := startupInfoEx{}
	startup.StartupInfo.Cb = uint32(unsafe.Sizeof(startup))
	startup.AttributeList = attributeList
	var process processInformation
	const extendedStartupInfoPresent = 0x00080000
	ok, _, createErr := createProcessAsUser.Call(
		token,
		uintptr(unsafe.Pointer(applicationName)),
		uintptr(unsafe.Pointer(&commandLine[0])),
		0, 0, 0,
		extendedStartupInfoPresent,
		0,
		uintptr(unsafe.Pointer(workingDirectory)),
		uintptr(unsafe.Pointer(&startup)),
		uintptr(unsafe.Pointer(&process)),
	)
	if ok == 0 { return fmt.Errorf("通过 Windows 桌面 Shell 独立启动 ACE 失败: %w", createErr) }
	if process.Thread != 0 { procCloseHandle.Call(process.Thread) }
	if process.Process != 0 { procCloseHandle.Call(process.Process) }
	return nil
}

func processHandleExited(handle uintptr) (bool, error) {
	waitResult, _, waitErr := kernel32.NewProc("WaitForSingleObject").Call(handle, 0)
	switch waitResult {
	case 0:
		return true, nil
	case 0x102:
		return false, nil
	default:
		return false, fmt.Errorf("WaitForSingleObject 失败: %v", waitErr)
	}
}

func serveHelper(conn net.Conn, eventConn net.Conn) error {
	reader := bufio.NewReader(conn)
	helperCtx,cancelHelper:=context.WithCancel(context.Background())
	defer cancelHelper()
	pushEvents:=make(chan helperEvent,2048)
	emit:=func(event helperEvent){select{case pushEvents<-event:case <-helperCtx.Done():}}
	writerDone:=make(chan struct{})
	go func(){
		defer close(writerDone)
		encoder:=json.NewEncoder(eventConn)
		for {
			select {
			case <-helperCtx.Done(): return
			case event:=<-pushEvents:
				_ = eventConn.SetWriteDeadline(time.Now().Add(15*time.Second))
				if err:=encoder.Encode(event);err!=nil{_ = conn.Close();return}
				_ = eventConn.SetWriteDeadline(time.Time{})
			}
		}
	}()
	defer func(){cancelHelper();_ = eventConn.Close();<-writerDone}()
	decoder := json.NewDecoder(reader)
	encoder := json.NewEncoder(conn)
	var monitor *processwatch.Monitor
	var guardCancel context.CancelFunc

	for {
		var req request
		if err := decoder.Decode(&req); err != nil {
			if monitor != nil {
				monitor.Stop()
			}
			return err
		}
		res := response{OK: true}
		switch req.Command {
		case "monitor_start":
			if monitor != nil {
				res.Error = "进程监控已经启动"
				res.OK = false
				break
			}
			// 同一 Riot 启动会话只触发一次；延迟短暂等待初始快照到齐，
			// 避免 ACE 已经运行但其快照事件尚未到达时重复启动。
			var aceStateMu sync.Mutex
			activeProcesses := map[uint32]processwatch.Event{}
			activeRiot := map[uint32]processwatch.Event{}
			aceLaunchAttempted := false
			sessionGeneration := uint64(0)
			sendDiagnostic := func(detail string) {
				event := processwatch.Event{Type: "diagnostic", ProcessName: "ACE-AutoStart", ProcessID: 1, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Detail: detail}
				emit(helperEvent{Type:"monitor",Events:[]processwatch.Event{event}})
			}
			var startErr error
			monitor, startErr = processwatch.Start(context.Background(), func(event processwatch.Event) {
				shouldLaunch := false
				var generation uint64
				var triggerEvent processwatch.Event
				aceStateMu.Lock()
				switch event.Type {
				case "start", "snapshot":
					activeProcesses[event.ProcessID] = event
					if strings.EqualFold(event.ProcessName, "RiotClientServices.exe") {
						if len(activeRiot) == 0 { sessionGeneration++ }
						activeRiot[event.ProcessID] = event
						if !aceLaunchAttempted {
							aceLaunchAttempted = true
							shouldLaunch = true
							generation = sessionGeneration
							triggerEvent = event
						}
					}
				case "stop":
					if current, ok := activeProcesses[event.ProcessID]; ok && strings.EqualFold(current.ProcessName, event.ProcessName) {
						delete(activeProcesses, event.ProcessID)
					}
					if strings.EqualFold(event.ProcessName, "RiotClientServices.exe") {
						delete(activeRiot, event.ProcessID)
						if len(activeRiot) == 0 {
							aceLaunchAttempted = false
							sessionGeneration++
						}
					}
				}
				aceStateMu.Unlock()
				if shouldLaunch {
					go func(expectedGeneration uint64, runtimeEvent processwatch.Event) {
						time.Sleep(2500 * time.Millisecond)
						aceStateMu.Lock()
						if sessionGeneration != expectedGeneration || len(activeRiot) == 0 {
							aceStateMu.Unlock()
							return
						}
					targetPath, resolveErr := resolveGameACEExecutable(runtimeEvent.ExecutablePath, runtimeEvent.ParentExecutablePath)
					if resolveErr != nil {
						aceStateMu.Unlock()
						sendDiagnostic("检测到 RiotClientServices.exe，但无法定位对应游戏目录的 ACE: " + resolveErr.Error())
						return
					}
					alreadyRunning := false
					for _, active := range activeProcesses {
						if strings.EqualFold(active.ProcessName, "SGuard64.exe") && strings.EqualFold(filepath.Clean(active.ExecutablePath), filepath.Clean(targetPath)) {
							alreadyRunning = true
							break
						}
					}
					aceStateMu.Unlock()
					if alreadyRunning {
						sendDiagnostic("检测到 RiotClientServices.exe；对应游戏目录的 ACE 已在运行，跳过重复启动: " + targetPath)
						return
					}
					if err := launchGameACE(targetPath); err != nil {
						sendDiagnostic("检测到 RiotClientServices.exe，但启动对应游戏目录 ACE 失败: " + err.Error())
						return
					}
					sendDiagnostic("检测到 RiotClientServices.exe，已请求启动对应游戏目录 ACE: " + targetPath)
	}(generation, triggerEvent)
				}
				emit(helperEvent{Type:"monitor",Events:[]processwatch.Event{event}})
			}, func(watchErr error) {
				event := processwatch.Event{Type: "diagnostic", ProcessName: "ACE-WMI", ProcessID: 1, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Detail: watchErr.Error()}
				emit(helperEvent{Type:"monitor",Events:[]processwatch.Event{event}})
			})
			if startErr != nil {
				res.OK = false
				res.Error = startErr.Error()
			}
		case "monitor_stop":
			if monitor != nil {
				monitor.Stop()
				monitor = nil
			}
		case "guard_start":
			if guardCancel != nil {
				res.OK = false
				res.Error = "进程存在状态监控已经启动"
				break
			}
			if len(req.Rules) == 0 {
				res.OK = false
				res.Error = "进程启动限制拦截列表为空"
				break
			}
			// The watcher must resolve the current parent executable image,
			// not compare its volatile PID with a PID saved before reboot.
			// Enable the helper's debug privilege before querying protected
			// parent processes so parent-path matching does not silently fail
			// merely because the desktop process cannot read that image.
			if err := enableDebugPrivilege(); err != nil {
				res.OK = false
				res.Error = fmt.Sprintf("启用进程身份读取权限失败: %v", err)
				break
			}
			guardCtx, cancel := context.WithCancel(context.Background())
			guardCancel = cancel
			startMessage:=fmt.Sprintf("管理员辅助进程已接受进程存在状态监控请求；规则数=%d",len(req.Rules))
			emit(helperEvent{Type:"guard_diagnostic",GuardDiagnostics:[]string{startMessage}})
			go func(rules []processguard.Rule) {
				err := processguard.WatchWithStatus(guardCtx, rules, func(message string) {
					emit(helperEvent{Type:"guard_diagnostic",GuardDiagnostics:[]string{message}})
				}, func(p processguard.Process) {
					// Forward both process-start and process-exit events to the desktop process.
					emit(helperEvent{Type:"guard_process",GuardEvents:[]processguard.Process{p}})
				})
				if err != nil && guardCtx.Err() == nil {
					message:="进程存在状态监控已退出："+err.Error()
					emit(helperEvent{Type:"guard_error",GuardError:err.Error(),GuardDiagnostics:[]string{message}})
				}
			}(append([]processguard.Rule(nil), req.Rules...))
		case "guard_stop":
			if guardCancel != nil {
				guardCancel()
				guardCancel = nil
			}
		case "process_status":
			if err := enableDebugPrivilege(); err != nil { res.OK=false; res.Error=err.Error(); break }
			if req.PID == 0 || strings.TrimSpace(req.Path) == "" || req.CreationTime == 0 { res.OK=false; res.Error="目标进程身份参数无效"; break }
			h, _, openErr := kernel32.NewProc("OpenProcess").Call(0x00100000|0x1000, 0, uintptr(req.PID))
			if h == 0 { if errno, ok := openErr.(syscall.Errno); ok && errno == 87 { res.Running=false; break }; res.OK=false; res.Error=fmt.Sprintf("检查目标进程失败: %v",openErr); break }
			exited, waitErr := processHandleExited(h)
			if waitErr != nil { procCloseHandle.Call(h); res.OK=false; res.Error=fmt.Sprintf("检查目标进程退出状态失败: %v",waitErr); break }
			if exited { procCloseHandle.Call(h); res.Running=false; break }
			var pathBuffer [32768]uint16
			pathLength := uint32(len(pathBuffer))
			gotPath, _, pathErr := kernel32.NewProc("QueryFullProcessImageNameW").Call(h,0,uintptr(unsafe.Pointer(&pathBuffer[0])),uintptr(unsafe.Pointer(&pathLength)))
			if gotPath == 0 {
				exited, waitErr = processHandleExited(h)
				procCloseHandle.Call(h)
				if waitErr == nil && exited { res.Running=false } else if waitErr != nil { res.OK=false; res.Error=fmt.Sprintf("检查目标进程退出状态失败: %v",waitErr) } else { res.OK=false; res.Error=fmt.Sprintf("读取目标进程映像路径失败: %v",pathErr) }
				break
			}
			currentPath := syscall.UTF16ToString(pathBuffer[:pathLength])
			var created, exitedTime, kernelTime, userTime syscall.Filetime
			gotTimes, _, timesErr := kernel32.NewProc("GetProcessTimes").Call(h,uintptr(unsafe.Pointer(&created)),uintptr(unsafe.Pointer(&exitedTime)),uintptr(unsafe.Pointer(&kernelTime)),uintptr(unsafe.Pointer(&userTime)))
			if gotTimes == 0 { procCloseHandle.Call(h); res.OK=false; res.Error=fmt.Sprintf("读取目标进程创建时间失败: %v",timesErr); break }
			currentCreation := uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
			if !strings.EqualFold(filepath.Clean(currentPath),filepath.Clean(req.Path)) || currentCreation != req.CreationTime { procCloseHandle.Call(h); res.Running=false; break }
			exited, waitErr = processHandleExited(h)
			procCloseHandle.Call(h)
			if waitErr != nil { res.OK=false; res.Error=fmt.Sprintf("等待目标进程状态失败: %v",waitErr) } else { res.Running=!exited }
		case "process_terminate":
			if err := enableDebugPrivilege(); err != nil { res.OK=false; res.Error=err.Error(); break }
			if req.PID==0 || strings.TrimSpace(req.Path)=="" || req.CreationTime==0 { res.OK=false; res.Error="目标进程 PID、创建时间或完整映像路径无效"; break }
			h,_,openErr:=kernel32.NewProc("OpenProcess").Call(0x00100000|0x0001|0x1000,0,uintptr(req.PID))
			if h==0 { res.OK=false; res.Error=fmt.Sprintf("打开目标进程失败: %v",openErr); break }
			exited,waitErr:=processHandleExited(h)
			if waitErr!=nil { procCloseHandle.Call(h); res.OK=false; res.Error=fmt.Sprintf("检查目标进程退出状态失败: %v",waitErr); break }
			if exited { procCloseHandle.Call(h); break }
			var pathBuffer [32768]uint16
			pathLength:=uint32(len(pathBuffer))
			gotPath,_,pathErr:=kernel32.NewProc("QueryFullProcessImageNameW").Call(h,0,uintptr(unsafe.Pointer(&pathBuffer[0])),uintptr(unsafe.Pointer(&pathLength)))
			if gotPath==0 {
				exited,waitErr=processHandleExited(h)
				procCloseHandle.Call(h)
				if waitErr==nil && exited { break }
				if waitErr!=nil { res.OK=false; res.Error=fmt.Sprintf("检查目标进程退出状态失败: %v",waitErr) } else { res.OK=false; res.Error=fmt.Sprintf("读取目标进程映像路径失败: %v",pathErr) }
				break
			}
			currentPath:=syscall.UTF16ToString(pathBuffer[:pathLength])
			var created,exitedTime,kernelTime,userTime syscall.Filetime
			gotTimes,_,timesErr:=kernel32.NewProc("GetProcessTimes").Call(h,uintptr(unsafe.Pointer(&created)),uintptr(unsafe.Pointer(&exitedTime)),uintptr(unsafe.Pointer(&kernelTime)),uintptr(unsafe.Pointer(&userTime)))
			if gotTimes==0 { procCloseHandle.Call(h); res.OK=false; res.Error=fmt.Sprintf("读取目标进程创建时间失败: %v",timesErr); break }
			currentCreation:=uint64(created.HighDateTime)<<32|uint64(created.LowDateTime)
			if !strings.EqualFold(filepath.Clean(currentPath),filepath.Clean(req.Path)) || currentCreation!=req.CreationTime { procCloseHandle.Call(h); res.OK=false; res.Error="目标进程身份或映像路径已变化，拒绝结束"; break }
			base:=strings.ToLower(filepath.Base(currentPath))
			protected:=map[string]bool{"sguard64.exe":true,"sguardsvc64.exe":true,"leagueclient.exe":true,"leagueclientux.exe":true,"league of legends.exe":true,"riotclientservices.exe":true,"riotclientux.exe":true,"tfttencentclient.exe":true,"tfttencentclient-win64-shipping.exe":true}
			if protected[base] { procCloseHandle.Call(h); res.OK=false; res.Error="目标属于 LOL/TFT/ACE 核心进程，拒绝结束"; break }
			terminated,_,termErr:=kernel32.NewProc("TerminateProcess").Call(h,1)
			procCloseHandle.Call(h)
			if terminated==0 { res.OK=false; res.Error=fmt.Sprintf("结束目标进程失败: %v",termErr) }
		case "priority_read":
			if req.PID == 0 {
				res.OK = false
				res.Error = "进程 PID 无效"
				break
			}
			state, readErr := priority.ReadPriority(req.PID)
			if readErr != nil {
				res.OK = false
				res.Error = readErr.Error()
			} else {
				res.Priority = &state
			}
		case "priority_set":
			if err := enableDebugPrivilege(); err != nil {
				res.OK = false
				res.Error = err.Error()
				break
			}
			if req.PID == 0 || req.CreationTime == 0 {
				res.OK = false
				res.Error = "进程身份参数无效"
				break
			}
			if req.PriorityClass != priority.PriorityIdle && req.PriorityClass != priority.PriorityBelowNormal && req.PriorityClass != priority.PriorityNormal && req.PriorityClass != priority.PriorityAboveNormal {
				res.OK = false
				res.Error = "管理员辅助进程拒绝不受支持的优先级等级"
				break
			}
			state, readErr := priority.ReadPriority(req.PID)
			if readErr != nil {
				res.OK = false
				res.Error = readErr.Error()
				break
			}
			baseName := strings.ToLower(filepath.Base(state.ExecutablePath))
			if state.CreationTime100ns != req.CreationTime || (baseName != "sguard64.exe" && baseName != "leagueclient.exe") {
				res.OK = false
				res.Error = "目标进程身份或映像名称不在允许列表中，拒绝修改优先级"
				break
			}
			if err := priority.SetPriorityClass(req.PID, req.CreationTime, req.PriorityClass); err != nil {
				res.OK = false
				res.Error = err.Error()
			}
		case "shutdown":
			if monitor != nil {
				monitor.Stop()
			}
			if guardCancel != nil { guardCancel() }
			_ = encoder.Encode(res)
			return nil
		default:
			res.OK = false
			res.Error = "不支持的管理员操作"
		}
		if err := encoder.Encode(res); err != nil {
			if monitor != nil {
				monitor.Stop()
			}
			return err
		}
	}
}

func ensureHelper() (*connection, error) {
	shared.mu.Lock()
	defer shared.mu.Unlock()
	if shared.c != nil {
		return shared.c, nil
	}
	listener,err:=net.Listen("tcp4","127.0.0.1:0")
	if err!=nil{return nil,fmt.Errorf("创建本地管理员通信端点失败: %w",err)}
	defer listener.Close()
	eventListener,err:=net.Listen("tcp4","127.0.0.1:0")
	if err!=nil{return nil,fmt.Errorf("创建管理员事件通信端点失败: %w",err)}
	defer eventListener.Close()
	acceptDeadline:=time.Now().Add(5*time.Minute)
	if tcp,ok:=listener.(*net.TCPListener);ok{_=tcp.SetDeadline(acceptDeadline)}
	if tcp,ok:=eventListener.(*net.TCPListener);ok{_=tcp.SetDeadline(acceptDeadline)}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return nil, fmt.Errorf("生成管理员通信令牌失败: %w", err)
	}
	token:=hex.EncodeToString(random)
	eventRandom:=make([]byte,32)
	if _,err:=rand.Read(eventRandom);err!=nil{return nil,fmt.Errorf("生成管理员事件令牌失败: %w",err)}
	eventToken:=hex.EncodeToString(eventRandom)
	executable, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("获取程序路径失败: %w", err)
	}
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, err := syscall.UTF16PtrFromString(executable)
	if err != nil {
		return nil, err
	}
	params,err:=syscall.UTF16PtrFromString(fmt.Sprintf("%s --ace-helper-address=%s --ace-helper-token=%s --ace-helper-event-address=%s --ace-helper-event-token=%s",helperArgument,listener.Addr().String(),token,eventListener.Addr().String(),eventToken))
	if err != nil {
		return nil, err
	}
	directory, _ := os.Getwd()
	dirPtr, _ := syscall.UTF16PtrFromString(directory)
	info := shellExecuteInfo{
		cbSize: uint32(unsafe.Sizeof(shellExecuteInfo{})),
		fMask:  0x00000040,
		lpVerb: verb, lpFile: file, lpParameters: params, lpDirectory: dirPtr,
		nShow: 0,
	}
	ok, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		if errno, isErrno := callErr.(syscall.Errno); isErrno && errno != 0 {
			if errno == 1223 {
				return nil, fmt.Errorf("用户取消了管理员授权")
			}
			return nil, fmt.Errorf("请求管理员授权失败: %w", errno)
		}
		return nil, fmt.Errorf("请求管理员授权失败")
	}
	if info.hProcess != 0 {
		defer procCloseHandle.Call(info.hProcess)
	}
	raw, err := listener.Accept()
	if err != nil {
		return nil, fmt.Errorf("等待管理员辅助进程连接失败: %w", err)
	}
	reader := bufio.NewReader(raw)
	_ = raw.SetReadDeadline(time.Now().Add(5 * time.Second))
	received, err := reader.ReadString('\n')
	if err != nil || strings.TrimSpace(received) != token {
		_ = raw.Close()
		return nil, fmt.Errorf("管理员辅助进程身份验证失败")
	}
	_ = raw.SetReadDeadline(time.Time{})
	eventRaw,err:=eventListener.Accept()
	if err!=nil{_=raw.Close();return nil,fmt.Errorf("等待管理员辅助事件连接失败: %w",err)}
	eventReader:=bufio.NewReader(eventRaw)
	_=eventRaw.SetReadDeadline(time.Now().Add(5*time.Second))
	receivedEventToken,eventErr:=eventReader.ReadString(10)
	if eventErr!=nil||strings.TrimSpace(receivedEventToken)!=eventToken{_=raw.Close();_=eventRaw.Close();return nil,fmt.Errorf("管理员辅助事件通道身份验证失败")}
	_=eventRaw.SetReadDeadline(time.Time{})
	c:=&connection{conn:raw,enc:json.NewEncoder(raw),dec:json.NewDecoder(reader)}
	shared.c=c
	go readHelperEvents(c,eventRaw,eventReader)
	return c,nil
}

func registerEventHandlers(h eventHandlers) uint64 {
	eventSubscribers.mu.Lock();defer eventSubscribers.mu.Unlock()
	eventSubscribers.next++;id:=eventSubscribers.next;eventSubscribers.items[id]=h;return id
}
func unregisterEventHandlers(id uint64){eventSubscribers.mu.Lock();delete(eventSubscribers.items,id);eventSubscribers.mu.Unlock()}
func dispatchHelperEvent(event helperEvent){
	eventSubscribers.mu.RLock()
	items:=make([]eventHandlers,0,len(eventSubscribers.items))
	for _,h:=range eventSubscribers.items{items=append(items,h)}
	eventSubscribers.mu.RUnlock()
	for _,h:=range items{
		switch event.Type{
		case "monitor": for _,v:=range event.Events{if h.process!=nil{h.process(v)}}
		case "guard_process":
			for _,v:=range event.GuardEvents{
				if h.diagnostic!=nil{h.diagnostic(fmt.Sprintf("主程序收到进程生命周期事件：%s PID=%d ParentPID=%d Path=%s CreationTime=%d",v.Name,v.PID,v.ParentPID,v.Path,v.CreationTime))}
				if h.guardProcess!=nil{h.guardProcess(v)}
			}
		case "guard_diagnostic": for _,v:=range event.GuardDiagnostics{if h.diagnostic!=nil{h.diagnostic(v)}}
		case "guard_error":
			for _,v:=range event.GuardDiagnostics{if h.diagnostic!=nil{h.diagnostic(v)}}
			if h.guardError!=nil&&event.GuardError!=""{h.guardError(errors.New(event.GuardError))}
		}
	}
}
func readHelperEvents(c *connection,conn net.Conn,reader *bufio.Reader){
	decoder:=json.NewDecoder(reader)
	for{
		var event helperEvent
		if err:=decoder.Decode(&event);err!=nil{
			shared.mu.Lock();if shared.c==c{shared.c=nil;_=c.conn.Close()};shared.mu.Unlock()
			eventSubscribers.mu.RLock()
			items:=make([]eventHandlers,0,len(eventSubscribers.items))
			for _,h:=range eventSubscribers.items{items=append(items,h)}
			eventSubscribers.mu.RUnlock()
			for _,h:=range items{
				channelErr:=fmt.Errorf("管理员辅助事件通道断开: %w",err)
				if h.monitorError!=nil{h.monitorError(channelErr)}
				if h.guardError!=nil{h.guardError(channelErr)}
			}
			_=conn.Close();return
		}
		dispatchHelperEvent(event)
	}
}

func invoke(req request) (response, error) {
	c, err := ensureHelper()
	if err != nil {
		return response{}, err
	}
	res, err := c.call(req)
	if err == nil {
		return res, nil
	}
	shared.mu.Lock()
	if shared.c == c {
		shared.c = nil
		_ = c.conn.Close()
	}
	shared.mu.Unlock()
	// Helper 意外退出时，在用户下一次实际请求管理员功能时重新请求 UAC。
	c, retryErr := ensureHelper()
	if retryErr != nil {
		return response{}, fmt.Errorf("管理员辅助进程连接中断，重新授权失败: %w", retryErr)
	}
	return c.call(req)
}

func (c *connection) call(req request) (response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.SetDeadline(time.Now().Add(15 * time.Second))
	defer c.conn.SetDeadline(time.Time{})
	if err := c.enc.Encode(req); err != nil {
		return response{}, err
	}
	var res response
	if err := c.dec.Decode(&res); err != nil {
		return response{}, err
	}
	return res, nil
}

// invokeWithoutRetry sends a best-effort command over the currently connected
// helper session without starting or re-authorizing the elevated helper.
// It is used by monitor shutdown and application cleanup paths.
func invokeWithoutRetry(req request) error {
	shared.mu.Lock()
	c := shared.c
	shared.mu.Unlock()
	if c == nil {
		return nil
	}
	_, err := c.call(req)
	return err
}

// StartProcessMonitor 通过独立事件连接接收管理员辅助进程推送的 WMI 事件。
func StartProcessMonitor(ctx context.Context,onEvent func(processwatch.Event),onError func(error))(func(),error){
	id:=registerEventHandlers(eventHandlers{process:onEvent,monitorError:onError})
	res,err:=invoke(request{Command:"monitor_start"})
	if err!=nil{unregisterEventHandlers(id);return nil,fmt.Errorf("启动管理员 WMI 监听失败: %w",err)}
	if !res.OK{unregisterEventHandlers(id);return nil,fmt.Errorf("启动管理员 WMI 监听失败: %s",res.Error)}
	var once sync.Once
	var stopContext func()bool
	stop:=func(){once.Do(func(){if stopContext!=nil{stopContext()};unregisterEventHandlers(id);_=invokeWithoutRetry(request{Command:"monitor_stop"})})}
	stopContext=context.AfterFunc(ctx,stop)
	return stop,nil
}

// StartProcessGuardMonitor 通过独立事件连接接收管理员辅助进程推送的进程限制事件。
func StartProcessGuardMonitor(ctx context.Context,rules []processguard.Rule,onProcess func(processguard.Process),onDiagnostic func(string),onError func(error))(func(),error){
	id:=registerEventHandlers(eventHandlers{guardProcess:onProcess,diagnostic:onDiagnostic,guardError:onError})
	res,err:=invoke(request{Command:"guard_start",Rules:rules})
	if err!=nil{unregisterEventHandlers(id);return nil,fmt.Errorf("启动管理员进程存在状态监控失败: %w",err)}
	if !res.OK{unregisterEventHandlers(id);return nil,fmt.Errorf("启动管理员进程拦截监听失败: %s",res.Error)}
	var once sync.Once
	var stopContext func()bool
	stop:=func(){once.Do(func(){if stopContext!=nil{stopContext()};unregisterEventHandlers(id);_=invokeWithoutRetry(request{Command:"guard_stop"})})}
	stopContext=context.AfterFunc(ctx,stop)
	return stop,nil
}

// ReadPriority 通过管理员辅助进程读取目标进程身份和优先级。
func ReadPriority(pid uint32) (priority.PriorityState, error) {
	res, err := invoke(request{Command: "priority_read", PID: pid})
	if err != nil {
		return priority.PriorityState{}, err
	}
	if !res.OK {
		return priority.PriorityState{}, errors.New(res.Error)
	}
	if res.Priority == nil {
		return priority.PriorityState{}, fmt.Errorf("管理员辅助进程未返回优先级状态")
	}
	return *res.Priority, nil
}

// RestorePriorityClass 仅复用当前已连接的 Helper，不在应用关闭或恢复路径额外弹出 UAC。
func RestorePriorityClass(pid uint32, creationTime100ns uint64, priorityClass uint32) error {
	shared.mu.Lock()
	c := shared.c
	shared.mu.Unlock()
	if c == nil {
		return fmt.Errorf("管理员辅助进程未连接；请先启动进程监控以建立授权会话")
	}
	res, err := c.call(request{Command: "priority_set", PID: pid, CreationTime: creationTime100ns, PriorityClass: priorityClass})
	if err != nil {
		return err
	}
	if !res.OK {
		return errors.New(res.Error)
	}
	return nil
}

// ReadPriorityIfConnected 只读取当前 Helper，不触发新的 UAC 授权，供应用退出清理使用。
func ReadPriorityIfConnected(pid uint32) (priority.PriorityState, error) {
	shared.mu.Lock()
	conn := shared.c
	shared.mu.Unlock()
	if conn == nil {
		return priority.PriorityState{}, fmt.Errorf("管理员辅助进程未连接")
	}
	res, err := conn.call(request{Command: "priority_read", PID: pid})
	if err != nil {
		return priority.PriorityState{}, err
	}
	if !res.OK {
		return priority.PriorityState{}, errors.New(res.Error)
	}
	if res.Priority == nil {
		return priority.PriorityState{}, fmt.Errorf("管理员辅助进程未返回优先级状态")
	}
	return *res.Priority, nil
}

// SetPriorityClass 将优先级修改请求发送给当前会话复用的管理员辅助进程。
func SetPriorityClass(pid uint32, creationTime100ns uint64, priorityClass uint32) error {
	res, err := invoke(request{Command: "priority_set", PID: pid, CreationTime: creationTime100ns, PriorityClass: priorityClass})
	if err != nil {
		return err
	}
	if !res.OK {
		return errors.New(res.Error)
	}
	return nil
}

func IsConnected() bool {
	shared.mu.Lock()
	defer shared.mu.Unlock()
	return shared.c != nil
}

// Close 在主程序退出时关闭管理员辅助进程。
func Close() {
	_ = invokeWithoutRetry(request{Command: "shutdown"})
	shared.mu.Lock()
	if shared.c != nil {
		_ = shared.c.conn.Close()
		shared.c = nil
	}
	shared.mu.Unlock()
}



// TerminateProcess 使用已连接或按需授权的管理员辅助进程结束目标；helper 会在同一进程句柄上核验 PID 对应的完整路径和核心进程保护名单。
func TerminateProcess(pid uint32, path string, creationTime uint64) error {
	res, err := invoke(request{Command:"process_terminate", PID:pid, Path:path, CreationTime:creationTime})
	if err != nil { return err }
	if !res.OK { return errors.New(res.Error) }
	return nil
}

// IsProcessRunning checks the same process instance, not merely the PID.
// A reused PID with a different creation time is treated as the original process having exited.
func IsProcessRunning(pid uint32, path string, creationTime uint64) (bool, error) {
	res, err := invoke(request{Command:"process_status", PID:pid, Path:path, CreationTime:creationTime})
	if err != nil { return false, err }
	if !res.OK { return false, errors.New(res.Error) }
	return res.Running, nil
}
