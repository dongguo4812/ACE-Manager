//go:build windows

package processwatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

const (
	th32csSnapProcess = 0x00000002
	processQueryLimitedInformation = 0x1000
	wbemTimedOut = uintptr(0x80043001)
	wbemSTimedOut = uintptr(0x00040004)
)

var (
	watchKernel32 = syscall.NewLazyDLL("kernel32.dll")
	procCreateToolhelp32Snapshot = watchKernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW = watchKernel32.NewProc("Process32FirstW")
	procProcess32NextW = watchKernel32.NewProc("Process32NextW")
	procOpenProcess = watchKernel32.NewProc("OpenProcess")
	procQueryFullProcessImageNameW = watchKernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle = watchKernel32.NewProc("CloseHandle")
)

type processEntry32 struct {
	Size uint32
	Usage uint32
	ProcessID uint32
	DefaultHeapID uintptr
	ModuleID uint32
	Threads uint32
	ParentProcessID uint32
	BasePriority int32
	Flags uint32
	ExeFile [260]uint16
}

type processInfo struct {
	Name string
	ParentPID uint32
}

var targetProcessNames = map[string]struct{}{
	"riotclientservices.exe": {},
	"riotclientux.exe": {},
	"leagueclient.exe": {},
	"leagueclientux.exe": {},
	"league of legends.exe": {},
	"tfttencentclient-win64-shipping.exe": {},
	"tfttencentclient.exe": {},
	"sguard64.exe": {},
	"sguardsvc64.exe": {},
}

type eventCallbackQueue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	items  []func()
	closed bool
	done   chan struct{}
}

func newEventCallbackQueue() *eventCallbackQueue {
	q := &eventCallbackQueue{done: make(chan struct{})}
	q.cond = sync.NewCond(&q.mu)
	go q.run()
	return q
}

func (q *eventCallbackQueue) enqueue(callback func()) {
	if callback == nil {
		return
	}
	q.mu.Lock()
	if !q.closed {
		q.items = append(q.items, callback)
		q.cond.Signal()
	}
	q.mu.Unlock()
}

func (q *eventCallbackQueue) run() {
	defer close(q.done)
	for {
		q.mu.Lock()
		for len(q.items) == 0 && !q.closed {
			q.cond.Wait()
		}
		if len(q.items) == 0 && q.closed {
			q.mu.Unlock()
			return
		}
		callback := q.items[0]
		q.items[0] = nil
		q.items = q.items[1:]
		q.mu.Unlock()
		callback()
	}
}

func (q *eventCallbackQueue) closeAndWait() {
	q.mu.Lock()
	q.closed = true
	q.cond.Broadcast()
	q.mu.Unlock()
	<-q.done
}

func startPlatformMonitor(ctx context.Context, onEvent func(Event), onError func(error)) (func(), error) {
	monitorCtx, cancel := context.WithCancel(ctx)
	ready := make(chan error, 1)
	done := make(chan struct{})
	callbacks := newEventCallbackQueue()
	dispatchEvent := func(event Event) {
		callbacks.enqueue(func() {
			if onEvent != nil {
				onEvent(event)
			}
		})
	}
	dispatchError := func(err error) {
		callbacks.enqueue(func() {
			if onError != nil {
				onError(err)
			}
		})
	}
	go func() {
		defer close(done)
		runNativeWMIMonitor(monitorCtx, dispatchEvent, dispatchError, ready)
		callbacks.closeAndWait()
	}()
	select {
	case err := <-ready:
		if err != nil {
			cancel()
			<-done
			return nil, err
		}
	case <-ctx.Done():
		cancel()
		<-done
		return nil, ctx.Err()
	case <-time.After(15 * time.Second):
		cancel()
		<-done
		return nil, fmt.Errorf("初始化 Windows WMI 事件监听超时")
	}
	return func() {
		cancel()
		<-done
	}, nil
}

func runNativeWMIMonitor(ctx context.Context, onEvent func(Event), onError func(error), ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		ready <- fmt.Errorf("初始化 WMI COM 环境失败: %w", err)
		return
	}
	defer ole.CoUninitialize()

	cache := make(map[uint32]Event)
	emit := func(event Event) {
		if onEvent != nil {
			onEvent(event)
		}
	}
	emitDiagnostic := func(detail string) {
		emit(Event{Type: "diagnostic", ProcessName: "ACE-WMI", ProcessID: uint32(os.Getpid()), Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Detail: detail})
	}

	initialized := false
	for ctx.Err() == nil {
		startSource, stopSource, err := createProcessEventSources()
		if err != nil {
			if !initialized {
				ready <- err
				return
			}
			if onError != nil {
				onError(fmt.Errorf("重新建立 WMI 进程事件订阅失败: %w", err))
			}
			if !waitForMonitorRetry(ctx) {
				return
			}
			continue
		}

		if err := reconcileProcesses(cache, emit); err != nil {
			emitDiagnostic("进程快照读取失败: " + err.Error())
		}
		if !initialized {
			emit(Event{Type: "ready", ProcessName: "ACE-WMI", ProcessID: uint32(os.Getpid()), Timestamp: time.Now().UTC().Format(time.RFC3339Nano)})
			ready <- nil
			initialized = true
		}

		nextReconcile := time.Now().Add(10 * time.Second)
		var watchErr error
		for ctx.Err() == nil {
			if err := consumeProcessEvent(startSource.IDispatch, "start", cache, emit); err != nil {
				if ctx.Err() != nil {
					break
				}
				if !isWBEMTimeout(err) {
					watchErr = fmt.Errorf("读取 WMI 进程启动事件失败: %w", err)
					break
				}
			}
			if err := consumeProcessEvent(stopSource.IDispatch, "stop", cache, emit); err != nil {
				if ctx.Err() != nil {
					break
				}
				if !isWBEMTimeout(err) {
					watchErr = fmt.Errorf("读取 WMI 进程退出事件失败: %w", err)
					break
				}
			}
			if time.Now().After(nextReconcile) {
				nextReconcile = time.Now().Add(10 * time.Second)
				if err := reconcileProcesses(cache, emit); err != nil {
					emitDiagnostic("进程快照校准失败: " + err.Error())
				}
			}
		}

		startSource.Close()
		stopSource.Close()
		if ctx.Err() != nil {
			return
		}
		if watchErr != nil && onError != nil {
			onError(watchErr)
		}
		if !waitForMonitorRetry(ctx) {
			return
		}
	}
}

func waitForMonitorRetry(ctx context.Context) bool {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func createProcessEventSources() (*ownedDispatch, *ownedDispatch, error) {
	unknown, err := oleutil.CreateObject("WbemScripting.SWbemLocator")
	if err != nil { return nil, nil, fmt.Errorf("创建 WMI 定位器失败: %w", err) }
	defer unknown.Release()
	locator, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil { return nil, nil, fmt.Errorf("获取 WMI 定位器接口失败: %w", err) }
	defer locator.Release()

	servicesVariant, err := oleutil.CallMethod(locator, "ConnectServer", ".", "root\\cimv2")
	if err != nil { return nil, nil, fmt.Errorf("连接 WMI 服务失败: %w", err) }
	defer servicesVariant.Clear()
	services := servicesVariant.ToIDispatch()
	if services == nil { return nil, nil, fmt.Errorf("WMI 服务未返回有效接口") }

	filter := make([]string, 0, len(targetProcessNames))
	for name := range targetProcessNames {
		filter = append(filter, "ProcessName = '"+name+"'")
	}
	where := strings.Join(filter, " OR ")
	startQuery := "SELECT * FROM Win32_ProcessStartTrace WHERE " + where
	stopQuery := "SELECT * FROM Win32_ProcessStopTrace WHERE " + where

	startVariant, err := oleutil.CallMethod(services, "ExecNotificationQuery", startQuery)
	if err != nil { return nil, nil, fmt.Errorf("订阅 WMI 进程启动事件失败: %w", err) }
	startSource := startVariant.ToIDispatch()
	if startSource == nil { _ = startVariant.Clear(); return nil, nil, fmt.Errorf("WMI 启动事件订阅无效") }

	stopVariant, err := oleutil.CallMethod(services, "ExecNotificationQuery", stopQuery)
	if err != nil {
		_ = startVariant.Clear()
		return nil, nil, fmt.Errorf("订阅 WMI 进程退出事件失败: %w", err)
	}
	stopSource := stopVariant.ToIDispatch()
	if stopSource == nil {
		_ = startVariant.Clear()
		_ = stopVariant.Clear()
		return nil, nil, fmt.Errorf("WMI 退出事件订阅无效")
	}
	// The VARIANTs own the IDispatch references; keep them alive until Close.
	return &ownedDispatch{IDispatch: startSource, variant: startVariant},
		&ownedDispatch{IDispatch: stopSource, variant: stopVariant}, nil
}

type ownedDispatch struct {
	*ole.IDispatch
	variant *ole.VARIANT
}

func (d *ownedDispatch) Close() {
	if d == nil { return }
	if d.variant != nil {
		_ = d.variant.Clear()
		d.variant = nil
	}
	d.IDispatch = nil
}

func consumeProcessEvent(source *ole.IDispatch, kind string, cache map[uint32]Event, emit func(Event)) error {
	variant, err := oleutil.CallMethod(source, "NextEvent", 250)
	if err != nil { return err }
	defer variant.Clear()
	eventObject := variant.ToIDispatch()
	if eventObject == nil { return fmt.Errorf("WMI %s 事件返回空对象", kind) }

	name := readWMIString(eventObject, "ProcessName")
	pid := readWMIUint32(eventObject, "ProcessID")
	parentPID := readWMIUint32(eventObject, "ParentProcessID")
	if name == "" || pid == 0 { return fmt.Errorf("WMI %s 事件缺少进程标识", kind) }
	if _, ok := targetProcessNames[strings.ToLower(name)]; !ok { return nil }

	if kind == "start" {
		if previous, ok := cache[pid]; ok {
			if strings.EqualFold(previous.ProcessName, name) { return nil }
			stopped := previous
			stopped.Type = "stop"
			stopped.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
			emit(stopped)
		}
		path := processImagePath(pid)
		parentPath := processImagePath(parentPID)
		parentName := filepath.Base(parentPath)
		if parentName == "." { parentName = "" }
		if parentName == "" {
			if processes, snapshotErr := snapshotProcesses(); snapshotErr == nil {
				parentName = processes[parentPID].Name
			}
		}
		record := Event{Type: "start", ProcessName: name, ProcessID: pid, ParentProcessID: parentPID, ParentProcessName: parentName, ParentExecutablePath: parentPath, ExecutablePath: path, Timestamp: time.Now().UTC().Format(time.RFC3339Nano)}
		cache[pid] = record
		emit(record)
		return nil
	}

	// A stop notification is authoritative for the PID/name reported by WMI.
	// Do not require a matching cache entry: the cache may have been rebuilt or
	// reconciled independently, while the app still has this process in its list.
	stoppedAt := time.Now().UTC().Format(time.RFC3339Nano)
	stopped := Event{
		Type: "stop",
		ProcessName: name,
		ProcessID: pid,
		ParentProcessID: parentPID,
		Timestamp: stoppedAt,
	}
	if previous, ok := cache[pid]; ok && strings.EqualFold(previous.ProcessName, name) {
		delete(cache, pid)
		stopped = previous
		stopped.Type = "stop"
		stopped.Timestamp = stoppedAt
	}
	emit(stopped)
	return nil
}

func reconcileProcesses(cache map[uint32]Event, emit func(Event)) error {
	processes, err := snapshotProcesses()
	if err != nil { return err }
	seen := make(map[uint32]struct{}, len(processes))
	pathCache := make(map[uint32]string)
	getPath := func(pid uint32) string {
		if pid == 0 { return "" }
		if path, ok := pathCache[pid]; ok { return path }
		path := processImagePath(pid)
		pathCache[pid] = path
		return path
	}
	for pid, info := range processes {
		if _, ok := targetProcessNames[strings.ToLower(info.Name)]; !ok { continue }
		seen[pid] = struct{}{}
		parent := processes[info.ParentPID]
		path := getPath(pid)
		parentPath := getPath(info.ParentPID)
		if current, ok := cache[pid]; ok && strings.EqualFold(current.ProcessName, info.Name) {
			if current.ExecutablePath == "" && path != "" { current.ExecutablePath = path }
			if current.ParentExecutablePath == "" && parentPath != "" { current.ParentExecutablePath = parentPath }
			if current.ParentProcessName == "" { current.ParentProcessName = parent.Name }
			cache[pid] = current
			continue
		}
		if previous, ok := cache[pid]; ok {
			stopped := previous
			stopped.Type = "stop"
			stopped.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
			emit(stopped)
		}
		record := Event{Type: "snapshot", ProcessName: info.Name, ProcessID: pid, ParentProcessID: info.ParentPID, ParentProcessName: parent.Name, ParentExecutablePath: parentPath, ExecutablePath: path, Timestamp: time.Now().UTC().Format(time.RFC3339Nano)}
		cache[pid] = record
		emit(record)
	}
	for pid, previous := range cache {
		if _, ok := seen[pid]; ok { continue }
		delete(cache, pid)
		stopped := previous
		stopped.Type = "stop"
		stopped.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
		emit(stopped)
	}
	return nil
}

func snapshotProcesses() (map[uint32]processInfo, error) {
	handle, _, callErr := procCreateToolhelp32Snapshot.Call(th32csSnapProcess, 0)
	if handle == ^uintptr(0) { return nil, fmt.Errorf("创建进程快照失败: %w", callErr) }
	defer procCloseHandle.Call(handle)
	processes := make(map[uint32]processInfo, 128)
	entry := processEntry32{Size: uint32(unsafe.Sizeof(processEntry32{}))}
	ok, _, callErr := procProcess32FirstW.Call(handle, uintptr(unsafe.Pointer(&entry)))
	if ok == 0 { return nil, fmt.Errorf("读取进程快照失败: %w", callErr) }
	for {
		name := syscall.UTF16ToString(entry.ExeFile[:])
		processes[entry.ProcessID] = processInfo{Name: name, ParentPID: entry.ParentProcessID}
		entry.Size = uint32(unsafe.Sizeof(processEntry32{}))
		ok, _, _ = procProcess32NextW.Call(handle, uintptr(unsafe.Pointer(&entry)))
		if ok == 0 { break }
	}
	return processes, nil
}

func processImagePath(pid uint32) string {
	if pid == 0 { return "" }
	handle, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if handle == 0 { return "" }
	defer procCloseHandle.Call(handle)
	buffer := make([]uint16, 32768)
	length := uint32(len(buffer))
	ok, _, _ := procQueryFullProcessImageNameW.Call(handle, 0, uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&length)))
	if ok == 0 { return "" }
	return syscall.UTF16ToString(buffer[:length])
}

func readWMIString(object *ole.IDispatch, name string) string {
	value, err := oleutil.GetProperty(object, name)
	if err != nil { return "" }
	defer value.Clear()
	return value.ToString()
}

func readWMIUint32(object *ole.IDispatch, name string) uint32 {
	value, err := oleutil.GetProperty(object, name)
	if err != nil { return 0 }
	defer value.Clear()
	switch number := value.Value().(type) {
	case uint32: return number
	case int32: return uint32(number)
	case uint16: return uint32(number)
	case int16: return uint32(number)
	case uint: return uint32(number)
	case int: return uint32(number)
	case uint64: return uint32(number)
	case int64: return uint32(number)
	default: return 0
	}
}

func isWBEMTimeout(err error) bool {
	if err == nil {
		return false
	}
	// WMI may surface a normal NextEvent wait expiration as localized COM
	// error text instead of the documented WBEM timeout HRESULT.
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "超时") || strings.Contains(message, "timed out") || strings.Contains(message, "timeout") {
		return true
	}
	var oleErr *ole.OleError
	if !errors.As(err, &oleErr) {
		return false
	}
	code := oleErr.Code()
	return code == wbemTimedOut || code == wbemSTimedOut
}
