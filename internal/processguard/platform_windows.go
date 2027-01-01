//go:build windows

package processguard

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

var (
	pgKernel32 = syscall.NewLazyDLL("kernel32.dll")
	pgNTDLL = syscall.NewLazyDLL("ntdll.dll")
	pgQuerySystemInformation = pgNTDLL.NewProc("NtQuerySystemInformation")
	pgOpenProcess = pgKernel32.NewProc("OpenProcess")
	pgQueryImage = pgKernel32.NewProc("QueryFullProcessImageNameW")
	pgGetProcessTimes = pgKernel32.NewProc("GetProcessTimes")
	pgClose = pgKernel32.NewProc("CloseHandle")
)

const (
	systemProcessInformation = 5
	statusInfoLengthMismatch  = uint32(0xC0000004)
	processQueryLimitedInformation = 0x1000
)

// These layouts follow SYSTEM_PROCESS_INFORMATION and UNICODE_STRING on both
// Windows x86 and x64. Pointer-sized fields intentionally use uintptr.
type pgUnicodeString struct {
	Length        uint16
	MaximumLength uint16
	Buffer        uintptr
}

type pgSystemProcessInformation struct {
	NextEntryOffset             uint32
	NumberOfThreads             uint32
	WorkingSetPrivateSize       int64
	HardFaultCount              uint32
	NumberOfThreadsHighWatermark uint32
	CycleTime                   uint64
	CreateTime                  int64
	UserTime                    int64
	KernelTime                  int64
	ImageName                   pgUnicodeString
	BasePriority                int32
	UniqueProcessID             uintptr
	InheritedFromUniqueProcessID uintptr
	HandleCount                 uint32
	SessionID                   uint32
	UniqueProcessKey             uintptr
}

func Scan() ([]Process, error) {
	return scanProcesses(nil)
}

// ScanMatchingNames returns detailed information only for processes whose
// executable names are in names. It is intended for rule-based monitoring.
func ScanMatchingNames(names []string) ([]Process, error) {
	return scanProcesses(processNameFilter(names))
}

func scanProcesses(filter map[string]struct{}) ([]Process, error) {
	// WMI provides an independent enumeration path. It is intentionally used
	// first so a malformed/partial native information buffer cannot silently
	// reduce the visible list to one process.
	processes, wmiErr := scanWMIProcesses(filter)
	if wmiErr == nil && (len(processes) > 0 || filter != nil) {
		return processes, nil
	}
	native, nativeErr := scanNativeProcesses(filter)
	if nativeErr == nil && len(native) > 0 {
		return native, nil
	}
	if wmiErr != nil && nativeErr != nil {
		return nil, fmt.Errorf("WMI 枚举失败：%v；Native API 枚举失败：%w", wmiErr, nativeErr)
	}
	if wmiErr != nil {
		return nil, wmiErr
	}
	return native, nativeErr
}

func scanNativeProcesses(filter map[string]struct{}) ([]Process, error) {
	buffer, err := querySystemProcessInformation()
	if err != nil {
		return nil, err
	}
	defer runtime.KeepAlive(buffer)

	base := uintptr(unsafe.Pointer(&buffer[0]))
	end := base + uintptr(len(buffer))
	headerSize := unsafe.Sizeof(pgSystemProcessInformation{})
	out := make([]Process, 0, 256)
	pathBuffer := make([]uint16, 32768)

	for offset := uintptr(0); ; {
		if offset > uintptr(len(buffer)) || uintptr(len(buffer))-offset < headerSize {
			return nil, fmt.Errorf("系统进程信息结构越界，偏移=%d", offset)
		}
		entry := (*pgSystemProcessInformation)(unsafe.Pointer(base + offset))
		pid := uint32(entry.UniqueProcessID)
		parentPID := uint32(entry.InheritedFromUniqueProcessID)
		name := processImageName(entry.ImageName, base, end)
		created := uint64(entry.CreateTime)

		if pid != 0 && (filter == nil || name == "" || matchesProcessName(filter, name)) {
			path, pathCreated := processDetailsWithBuffer(pid, pathBuffer)
			if path != "" {
				name = filepath.Base(path)
			}
			if pathCreated != 0 {
				created = pathCreated
			}
			if name == "" {
				name = fmt.Sprintf("PID %d", pid)
			}
			if matchesProcessName(filter, name) {
				out = append(out, Process{
					PID: pid, ParentPID: parentPID, Name: name,
					Path: path, CreationTime: created,
				})
			}
		}

		next := entry.NextEntryOffset
		if next == 0 {
			break
		}
		if uintptr(next) < headerSize || uintptr(next) > uintptr(len(buffer))-offset {
			return nil, fmt.Errorf("系统进程信息链表偏移无效：%d", next)
		}
		offset += uintptr(next)
	}
	return out, nil
}

func buildWMIProcessQuery(filter map[string]struct{}) (string, error) {
	const base = "SELECT Name, ProcessId, ParentProcessId, ExecutablePath FROM Win32_Process"
	if filter == nil {
		return base, nil
	}
	if len(filter) == 0 {
		return "", nil
	}

	names := make([]string, 0, len(filter))
	for name := range filter {
		name = strings.TrimSpace(name)
		if name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "", nil
	}
	sort.Strings(names)

	conditions := make([]string, 0, len(names))
	for _, name := range names {
		// WQL treats backslash as its escape character, including inside
		// single-quoted string literals.
		name = strings.ReplaceAll(name, "\\", "\\\\")
		name = strings.ReplaceAll(name, "'", "\\'")
		conditions = append(conditions, "Name = '"+name+"'")
	}
	return base + " WHERE (" + strings.Join(conditions, " OR ") + ")", nil
}

type wmiProcessScanner struct {
	unknown  *ole.IUnknown
	locator  *ole.IDispatch
	server   *ole.VARIANT
	services *ole.IDispatch
}

func openWMIProcessScanner() (*wmiProcessScanner, error) {
	s := &wmiProcessScanner{}
	unknown, err := oleutil.CreateObject("WbemScripting.SWbemLocator")
	if err != nil {
		return nil, err
	}
	s.unknown = unknown
	locator, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		s.Close()
		return nil, err
	}
	s.locator = locator
	server, err := oleutil.CallMethod(locator, "ConnectServer", ".", "root\\\\cimv2")
	if err != nil {
		s.Close()
		return nil, err
	}
	s.server = server
	s.services = server.ToIDispatch()
	if s.services == nil {
		s.Close()
		return nil, fmt.Errorf("WMI 服务连接无效")
	}
	return s, nil
}

func (s *wmiProcessScanner) Close() {
	if s == nil {
		return
	}
	if s.server != nil {
		s.server.Clear()
		s.server = nil
	}
	if s.locator != nil {
		s.locator.Release()
		s.locator = nil
	}
	if s.unknown != nil {
		s.unknown.Release()
		s.unknown = nil
	}
	s.services = nil
}

func scanWMIProcesses(filter map[string]struct{}) ([]Process, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		return nil, fmt.Errorf("初始化 WMI COM 失败: %w", err)
	}
	defer ole.CoUninitialize()
	scanner, err := openWMIProcessScanner()
	if err != nil {
		return nil, err
	}
	defer scanner.Close()
	return scanner.scan(filter)
}

func (s *wmiProcessScanner) scan(filter map[string]struct{}) ([]Process, error) {
	if s == nil || s.services == nil {
		return nil, fmt.Errorf("WMI 服务连接未初始化")
	}
	query, err := buildWMIProcessQuery(filter)
	if err != nil {
		return nil, err
	}
	if filter != nil && query == "" {
		return []Process{}, nil
	}
	result, err := oleutil.CallMethod(s.services, "ExecQuery", query, "WQL", 0)
	if err != nil { return nil, fmt.Errorf("查询 Win32_Process 失败: %w", err) }
	defer result.Clear()
	collection := result.ToIDispatch()
	if collection == nil { return nil, fmt.Errorf("WMI 进程集合无效") }

	countValue, err := oleutil.GetProperty(collection, "Count")
	if err != nil { return nil, fmt.Errorf("读取 WMI 进程数量失败: %w", err) }
	count := variantUint(countValue)
	countValue.Clear()
	if count == 0 { return nil, fmt.Errorf("WMI 返回的进程数量为 0") }

	out := make([]Process, 0, count)
	for i := uint32(0); i < count; i++ {
		item, itemErr := oleutil.CallMethod(collection, "ItemIndex", int(i))
		if itemErr != nil { continue }
		obj := item.ToIDispatch()
		if obj == nil { item.Clear(); continue }
		name := getString(obj, "Name")
		path := ""
		if filter != nil && name == "" {
			path = getString(obj, "ExecutablePath")
			if path != "" {
				name = filepath.Base(path)
			}
		}
		if !matchesProcessName(filter, name) {
			item.Clear()
			obj.Release()
			continue
		}
		pid := getUint(obj, "ProcessId")
		parentPID := getUint(obj, "ParentProcessId")
		if path == "" {
			path = getString(obj, "ExecutablePath")
		}
		item.Clear()
		obj.Release()
		if pid == 0 { continue }
		if name == "" { name = filepath.Base(path) }
		if name == "" { name = fmt.Sprintf("PID %d", pid) }
		// WMI's ExecutablePath may be empty for processes whose image path
		// cannot be queried through the WMI provider. Query the process handle
		// as a fallback and keep that full path instead of discarding it.
		detailPath, created := processDetails(pid)
		if strings.TrimSpace(path) == "" {
			path = detailPath
		}
		if path != "" {
			name = filepath.Base(path)
		}
		out = append(out, Process{PID: pid, ParentPID: parentPID, Name: name, Path: path, CreationTime: created})
	}
	if len(out) == 0 && filter == nil { return nil, fmt.Errorf("WMI 查询到 %d 个条目，但未能读取任何有效 PID", count) }
	return out, nil
}

func variantUint(v *ole.VARIANT) uint32 {
	if v == nil { return 0 }
	switch x := v.Value().(type) {
	case uint32: return x
	case int32: if x > 0 { return uint32(x) }
	case uint16: return uint32(x)
	case int16: if x > 0 { return uint32(x) }
	case uint64: return uint32(x)
	case int64: if x > 0 { return uint32(x) }
	case int: if x > 0 { return uint32(x) }
	case uint: return uint32(x)
	}
	return 0
}

func querySystemProcessInformation() ([]byte, error) {
	size := uintptr(1 << 20)
	for attempts := 0; attempts < 8; attempts++ {
		buffer := make([]byte, size)
		var returned uint32
		status, _, _ := pgQuerySystemInformation.Call(
			systemProcessInformation,
			uintptr(unsafe.Pointer(&buffer[0])),
			size,
			uintptr(unsafe.Pointer(&returned)),
		)
		runtime.KeepAlive(buffer)
		code := uint32(status)
		if code == 0 {
			if returned == 0 || uintptr(returned) > size {
				return nil, fmt.Errorf("NtQuerySystemInformation 返回了无效长度：%d", returned)
			}
			return buffer[:returned], nil
		}
		if code != statusInfoLengthMismatch {
			return nil, fmt.Errorf("NtQuerySystemInformation 失败：NTSTATUS 0x%08X", code)
		}
		next := size * 2
		if returned > 0 && uintptr(returned) > size {
			next = uintptr(returned) + (1 << 16)
		}
		if next <= size || next > 256<<20 {
			return nil, fmt.Errorf("系统进程信息缓冲区大小异常：%d", next)
		}
		size = next
	}
	return nil, fmt.Errorf("系统进程信息缓冲区多次扩容后仍不足")
}

func processImageName(value pgUnicodeString, base, end uintptr) string {
	if value.Buffer == 0 || value.Length == 0 || value.Length%2 != 0 {
		return ""
	}
	length := uintptr(value.Length)
	if value.Buffer < base || value.Buffer > end || length > end-value.Buffer {
		return ""
	}
	units := unsafe.Slice((*uint16)(unsafe.Pointer(value.Buffer)), int(length/2))
	return syscall.UTF16ToString(units)
}

// VerifyProcessIdentity reopens the selected PID and verifies its creation
// time and full image path without depending on a second global process scan.
func VerifyProcessIdentity(snapshot Process) (Process, error) {
	if snapshot.PID == 0 {
		return Process{}, fmt.Errorf("无效 PID")
	}
	if strings.TrimSpace(snapshot.Path) == "" {
		return Process{}, fmt.Errorf("PID %d 缺少完整映像路径，请重新扫描", snapshot.PID)
	}
	path, created := processDetails(snapshot.PID)
	if path == "" {
		return Process{}, fmt.Errorf("无法重新读取 PID %d 的完整映像路径；进程可能已退出或权限不足", snapshot.PID)
	}
	if !strings.EqualFold(filepath.Clean(path), filepath.Clean(snapshot.Path)) {
		return Process{}, fmt.Errorf("PID %d 的映像路径已变化，请重新扫描（当前：%s）", snapshot.PID, path)
	}
	return Process{
		PID: snapshot.PID,
		ParentPID: snapshot.ParentPID,
		Name: filepath.Base(path),
		Path: path,
		CreationTime: created,
	}, nil
}

func processDetails(pid uint32) (string, uint64) {
	return processDetailsWithBuffer(pid, make([]uint16, 32768))
}

func processDetailsWithBuffer(pid uint32, buf []uint16) (string, uint64) {
	if pid == 0 || len(buf) == 0 {
		return "", 0
	}
	h, _, _ := pgOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if h == 0 {
		return "", 0
	}
	defer pgClose.Call(h)

	var path string
	n := uint32(len(buf))
	if ok, _, _ := pgQueryImage.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); ok != 0 {
		path = syscall.UTF16ToString(buf[:n])
	}
	var created, exited, kernel, user syscall.Filetime
	var creation uint64
	if ok, _, _ := pgGetProcessTimes.Call(h, uintptr(unsafe.Pointer(&created)), uintptr(unsafe.Pointer(&exited)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user))); ok != 0 {
		creation = uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
	}
	return path, creation
}

func creationTime(pid uint32) uint64 {
	_, created := processDetails(pid)
	return created
}

func imagePath(pid uint32) string {
	path, _ := processDetails(pid)
	return path
}

func Watch(ctx context.Context, rules []Rule, onProcess func(Process)) error {
	return WatchWithStatus(ctx, rules, nil, onProcess)
}

// WatchWithStatus reports readiness after the presence-monitoring loop is initialized.
func WatchWithStatus(ctx context.Context, rules []Rule, onReady func(string), onProcess func(Process)) error {
	// Keep the COM apartment and WMI connection on one dedicated OS thread
	// for the full lifetime of this watcher.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// This is a presence monitor, not a process-start event subscription.
	// Scan only configured executable names, and do so immediately so processes
	// that were already running when monitoring began are handled.
	names := make(map[string]struct{}, len(rules))
	for _, rule := range rules {
		names[strings.ToLower(strings.TrimSpace(rule.Name))] = struct{}{}
	}
	if len(names) == 0 {
		return fmt.Errorf("进程拦截规则为空")
	}

	comInitialized := false
	var scanner *wmiProcessScanner
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		if onReady != nil {
			onReady("初始化 WMI COM 失败，将使用 Native API 扫描并继续重试：" + err.Error())
		}
	} else {
		comInitialized = true
		if opened, err := openWMIProcessScanner(); err != nil {
			if onReady != nil {
				onReady("建立 WMI 连接失败，将使用 Native API 扫描：" + err.Error())
			}
		} else {
			scanner = opened
		}
	}
	defer func() {
		// Release WMI COM objects before uninitializing the apartment.
		if scanner != nil {
			scanner.Close()
		}
		if comInitialized {
			ole.CoUninitialize()
		}
	}()

	if onReady != nil {
		onReady(fmt.Sprintf("进程存在状态轮询已启动；规则进程名：%s；检查间隔：10 秒", strings.Join(ruleNames(rules), ", ")))
	}

	scan := func() error {
		filter := processNameFilter(ruleNames(rules))
		var processes []Process
		var wmiErr error
		if scanner == nil && comInitialized {
			// Retry connection establishment after an earlier connection failure.
			if reopened, err := openWMIProcessScanner(); err == nil {
				scanner = reopened
			} else {
				wmiErr = err
			}
		}
		if scanner == nil {
			if wmiErr == nil {
				wmiErr = fmt.Errorf("WMI 连接当前不可用")
			}
		} else {
			processes, wmiErr = scanner.scan(filter)
			if wmiErr != nil {
				// Drop a possibly stale connection; the next poll will reconnect.
				scanner.Close()
				scanner = nil
			}
		}
		if wmiErr != nil {
			native, nativeErr := scanNativeProcesses(filter)
			if nativeErr == nil {
				processes = native
			} else {
				return fmt.Errorf("WMI 枚举失败：%v；Native API 枚举失败：%w", wmiErr, nativeErr)
			}
		}
		for _, p := range processes {
			if _, ok := names[strings.ToLower(strings.TrimSpace(p.Name))]; !ok {
				continue
			}
			// A scan returns one entry per process instance (PID). Never
			// deduplicate by executable path: all same-path instances must
			// reach the termination handler independently.
			if onProcess != nil {
				onProcess(p)
			}
		}
		return nil
	}

	if err := scan(); err != nil && onReady != nil {
		onReady("首次进程存在状态扫描失败，将继续重试：" + err.Error())
	}
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := scan(); err != nil && onReady != nil {
				onReady("进程存在状态扫描失败，将继续重试：" + err.Error())
			}
		}
	}
}

func ruleNames(rules []Rule) []string {
	names := make([]string, 0, len(rules))
	for _, rule := range rules {
		names = append(names, rule.Name)
	}
	return names
}

func getString(d *ole.IDispatch, n string) string {
	v, e := oleutil.GetProperty(d, n)
	if e != nil { return "" }
	defer v.Clear()
	return v.ToString()
}

func getUint(d *ole.IDispatch, n string) uint32 {
	v, e := oleutil.GetProperty(d, n)
	if e != nil { return 0 }
	defer v.Clear()
	switch x := v.Value().(type) {
	case uint32: return x
	case int32: return uint32(x)
	case uint16: return uint32(x)
	case int16: return uint32(x)
	case uint64: return uint32(x)
	case int64: return uint32(x)
	case int: return uint32(x)
	case uint: return uint32(x)
	}
	return 0
}

func isTimeout(err error) bool {
	if err == nil {
		return false
	}
	// SWbemEventSource.NextEvent reports its normal wait expiration through
	// localized COM error text on some Windows/Provider combinations rather
	// than one of the two WBEM HRESULTs below.
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "超时") || strings.Contains(message, "timed out") || strings.Contains(message, "timeout") {
		return true
	}
	var oe *ole.OleError
	if !errors.As(err, &oe) {
		return false
	}
	c := oe.Code()
	return c == 0x80043001 || c == 0x00040004
}

func Terminate(p Process) error {
	if p.PID == 0 { return fmt.Errorf("无效 PID") }
	path := imagePath(p.PID)
	if path == "" || !strings.EqualFold(filepath.Clean(path), filepath.Clean(p.Path)) {
		return fmt.Errorf("进程映像路径已变化，拒绝结束")
	}
	h, _, e := pgOpenProcess.Call(0x0001|processQueryLimitedInformation, 0, uintptr(p.PID))
	if h == 0 { return fmt.Errorf("打开目标进程失败: %w", e) }
	defer pgClose.Call(h)
	ok, _, e := pgKernel32.NewProc("TerminateProcess").Call(h, 1)
	if ok == 0 { return fmt.Errorf("结束目标进程失败: %w", e) }
	time.Sleep(10 * time.Millisecond)
	return nil
}
