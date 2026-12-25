//go:build windows

package ace

import (
 "syscall"
 "unsafe"
)

var (
 driveKernel32=syscall.NewLazyDLL("kernel32.dll")
 procGetLogicalDrives=driveKernel32.NewProc("GetLogicalDrives")
 procGetDriveType=driveKernel32.NewProc("GetDriveTypeW")
)

const (
 driveRemovable=2
 driveFixed=3
)

func windowsDriveRoots()[]string{
 mask,_,_:=procGetLogicalDrives.Call()
 if mask==0{return nil}
 roots:=make([]string,0,8)
 for index:=0;index<26;index++{
  if uint32(mask)&(uint32(1)<<index)==0{continue}
  root:=string(rune('A'+index))+":\\"
  ptr,err:=syscall.UTF16PtrFromString(root)
  if err!=nil{continue}
  kind,_,_:=procGetDriveType.Call(uintptr(unsafe.Pointer(ptr)))
  if kind==driveFixed||kind==driveRemovable{roots=append(roots,root[:2])}
 }
 return roots
}
