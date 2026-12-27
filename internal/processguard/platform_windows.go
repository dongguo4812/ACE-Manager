//go:build windows

package processguard

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

const snapProcess=0x00000002
var (
	pgKernel32=syscall.NewLazyDLL("kernel32.dll")
	pgPSAPI=syscall.NewLazyDLL("psapi.dll")
	pgEnumProcesses=pgPSAPI.NewProc("EnumProcesses")
	pgCreateSnapshot=pgKernel32.NewProc("CreateToolhelp32Snapshot")
	pgProcessFirst=pgKernel32.NewProc("Process32FirstW")
	pgProcessNext=pgKernel32.NewProc("Process32NextW")
	pgOpenProcess=pgKernel32.NewProc("OpenProcess")
	pgQueryImage=pgKernel32.NewProc("QueryFullProcessImageNameW")
	pgGetProcessTimes=pgKernel32.NewProc("GetProcessTimes")
	pgClose=pgKernel32.NewProc("CloseHandle")
)

type entry32 struct { Size,Usage,PID uint32; Heap uintptr; Module,Threads,Parent uint32; Priority int32; Flags uint32; Exe [260]uint16 }

func Scan() ([]Process,error) {
	// EnumProcesses 枚举系统中的 PID，不依赖 PROCESSENTRY32 的结构布局；
	// Toolhelp 快照仅用于补充父 PID 和在映像路径不可读时的进程名。
	pids:=make([]uint32,4096)
	for {
		var needed uint32
		ok,_,err:=pgEnumProcesses.Call(
			uintptr(unsafe.Pointer(&pids[0])),
			uintptr(len(pids)*int(unsafe.Sizeof(uint32(0)))),
			uintptr(unsafe.Pointer(&needed)),
		)
		if ok==0 { return nil,fmt.Errorf("枚举 Windows 进程失败: %w",err) }
		count:=int(needed)/int(unsafe.Sizeof(uint32(0)))
		if count<len(pids) {
			pids=pids[:count]
			break
		}
		if len(pids)>=1<<20 { return nil,fmt.Errorf("Windows 进程数量异常，无法完成枚举") }
		pids=make([]uint32,len(pids)*2)
	}

	parentPIDs:=make(map[uint32]uint32,len(pids))
	names:=make(map[uint32]string,len(pids))
	snapshot,_,snapErr:=pgCreateSnapshot.Call(snapProcess,0)
	if snapshot!=^uintptr(0) {
		ent:=entry32{Size:uint32(unsafe.Sizeof(entry32{}))}
		if first,_,_:=pgProcessFirst.Call(snapshot,uintptr(unsafe.Pointer(&ent))); first!=0 {
			for {
				parentPIDs[ent.PID]=ent.Parent
				names[ent.PID]=syscall.UTF16ToString(ent.Exe[:])
				ent.Size=uint32(unsafe.Sizeof(entry32{}))
				next,_,_:=pgProcessNext.Call(snapshot,uintptr(unsafe.Pointer(&ent)))
				if next==0 { break }
			}
		}
		pgClose.Call(snapshot)
	} else {
		_ = snapErr // PID 枚举仍可继续；父 PID 信息允许暂缺。
	}

	out:=make([]Process,0,len(pids))
	pathBuffer:=make([]uint16,32768)
	for _,pid:=range pids {
		if pid==0 { continue }
		path,created:=processDetailsWithBuffer(pid,pathBuffer)
		name:=names[pid]
		if path!="" {
			base:=filepath.Base(path)
			if base!="." && base!="" { name=base }
		}
		if name=="" { continue }
		out=append(out,Process{PID:pid,ParentPID:parentPIDs[pid],Name:name,Path:path,CreationTime:created})
	}
	return out,nil
}

func processDetails(pid uint32) (string,uint64) {
	return processDetailsWithBuffer(pid,make([]uint16,32768))
}

func processDetailsWithBuffer(pid uint32,buf []uint16) (string,uint64) {
	if pid==0 || len(buf)==0 { return "",0 }
	h,_,_:=pgOpenProcess.Call(0x1000,0,uintptr(pid))
	if h==0 { return "",0 }
	defer pgClose.Call(h)
	var path string
	n:=uint32(len(buf))
	if ok,_,_:=pgQueryImage.Call(h,0,uintptr(unsafe.Pointer(&buf[0])),uintptr(unsafe.Pointer(&n))); ok!=0 {
		path=syscall.UTF16ToString(buf[:n])
	}
	var created,exited,kernel,user syscall.Filetime
	var creation uint64
	if ok,_,_:=pgGetProcessTimes.Call(h,uintptr(unsafe.Pointer(&created)),uintptr(unsafe.Pointer(&exited)),uintptr(unsafe.Pointer(&kernel)),uintptr(unsafe.Pointer(&user))); ok!=0 {
		creation=uint64(created.HighDateTime)<<32|uint64(created.LowDateTime)
	}
	return path,creation
}

func creationTime(pid uint32) uint64 {
	_,created:=processDetails(pid)
	return created
}

func imagePath(pid uint32) string {
	h,_,_:=pgOpenProcess.Call(0x1000,0,uintptr(pid)); if h==0{return ""}
	defer pgClose.Call(h)
	buf:=make([]uint16,32768); n:=uint32(len(buf))
	ok,_,_:=pgQueryImage.Call(h,0,uintptr(unsafe.Pointer(&buf[0])),uintptr(unsafe.Pointer(&n)))
	if ok==0{return ""}
	return syscall.UTF16ToString(buf[:n])
}

func Watch(ctx context.Context,rules []Rule,onProcess func(Process)) error {
	runtime.LockOSThread(); defer runtime.UnlockOSThread()
	if err:=ole.CoInitializeEx(0,ole.COINIT_MULTITHREADED); err!=nil{return fmt.Errorf("初始化 WMI COM 失败: %w",err)}
	defer ole.CoUninitialize()
	conditions:=make([]string,0,len(rules))
	for _,r:=range rules { name:=strings.ReplaceAll(r.Name,"'","''"); conditions=append(conditions,"ProcessName = '"+name+"'") }
	query:="SELECT * FROM Win32_ProcessStartTrace WHERE "+strings.Join(conditions," OR ")
	unknown,err:=oleutil.CreateObject("WbemScripting.SWbemLocator"); if err!=nil{return err}; defer unknown.Release()
	locator,err:=unknown.QueryInterface(ole.IID_IDispatch); if err!=nil{return err}; defer locator.Release()
	sv,err:=oleutil.CallMethod(locator,"ConnectServer",".","root\\cimv2"); if err!=nil{return err}; defer sv.Clear()
	services:=sv.ToIDispatch(); if services==nil{return fmt.Errorf("WMI 服务连接无效")}
	sub,err:=oleutil.CallMethod(services,"ExecNotificationQuery",query); if err!=nil{return fmt.Errorf("创建 WMI 动态订阅失败: %w",err)}; defer sub.Clear()
	source:=sub.ToIDispatch(); if source==nil{return fmt.Errorf("WMI 订阅对象无效")}
	for ctx.Err()==nil {
		v,err:=oleutil.CallMethod(source,"NextEvent",250)
		if err!=nil {
			if isTimeout(err){continue}
			return fmt.Errorf("读取 WMI 进程启动事件失败: %w",err)
		}
		obj:=v.ToIDispatch()
		if obj==nil {v.Clear();continue}
		name:=getString(obj,"ProcessName"); pid:=getUint(obj,"ProcessID"); parent:=getUint(obj,"ParentProcessID")
		v.Clear()
		if pid==0||name==""{continue}
		path:=imagePath(pid); parentPath:=imagePath(parent)
		parentName:=filepath.Base(parentPath); if parentName=="."{parentName=""}
		if onProcess!=nil {onProcess(Process{PID:pid,ParentPID:parent,Name:name,Path:path,CreationTime:creationTime(pid)})}
	}
	return nil
}

func getString(d *ole.IDispatch,n string)string{v,e:=oleutil.GetProperty(d,n);if e!=nil{return ""};defer v.Clear();return v.ToString()}
func getUint(d *ole.IDispatch,n string)uint32{v,e:=oleutil.GetProperty(d,n);if e!=nil{return 0};defer v.Clear();switch x:=v.Value().(type){case uint32:return x;case int32:return uint32(x);case uint16:return uint32(x);case int16:return uint32(x);case uint64:return uint32(x);case int64:return uint32(x);case int:return uint32(x);case uint:return uint32(x)};return 0}
func isTimeout(err error)bool{var oe *ole.OleError;if !errorsAs(err,&oe){return false};c:=oe.Code();return c==0x80043001||c==0x00040004}
func errorsAs(err error,target any)bool{return errors.As(err,target)}

func Terminate(p Process) error {
	if p.PID==0{return fmt.Errorf("无效 PID")}
	path:=imagePath(p.PID)
	if path==""||!strings.EqualFold(filepath.Clean(path),filepath.Clean(p.Path)){return fmt.Errorf("进程映像路径已变化，拒绝结束")}
	h,_,e:=pgOpenProcess.Call(0x0001|0x1000,0,uintptr(p.PID));if h==0{return fmt.Errorf("打开目标进程失败: %w",e)}
	defer pgClose.Call(h)
	ok,_,e:=pgKernel32.NewProc("TerminateProcess").Call(h,1)
	if ok==0{return fmt.Errorf("结束目标进程失败: %w",e)}
	time.Sleep(10*time.Millisecond)
	return nil
}
