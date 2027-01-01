package app

import (
 "context"
 "crypto/rand"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "os"
 "path/filepath"
 "strings"
 "time"
 "github.com/dongguo4812/ACE-Manager/internal/ace"
)

func(s *Service)StartACEScan(roots []string)(string,error){if len(roots)==0{roots=ace.DefaultScanRoots()};if len(roots)==0{return "",fmt.Errorf("没有可扫描的默认目录，请添加自定义目录")};var b [12]byte;if _,e:=rand.Read(b[:]);e!=nil{return "",fmt.Errorf("生成扫描任务编号失败：%w",e)};id:=hex.EncodeToString(b[:]);ctx,cancel:=context.WithCancel(context.Background());task:=&scanTask{status:ACEScanStatus{ID:id,State:"running",Instances:[]ace.Instance{},Issues:[]ace.ScanIssue{}}};s.mu.Lock();for oldID,oldTask:=range s.scans{if oldTask.status.State!="running"{delete(s.scans,oldID)}};for runningID,runningTask:=range s.scans{if runningTask.status.State=="running"{s.mu.Unlock();cancel();return "",fmt.Errorf("ACE 扫描任务正在运行，任务编号：%s",runningID)}};s.scans[id]=task;s.mu.Unlock();s.logger.Info("ACE 实例扫描已开始","scan_id",id,"roots",roots)
 go func(){r,e:=ace.ScanContext(ctx,roots,8,func(p ace.ScanProgress){s.mu.Lock();if t,ok:=s.scans[id];ok{t.status.CurrentPath=p.CurrentPath;t.status.ScannedDirectories=p.ScannedDirectories;t.status.FoundCandidates=p.FoundCandidates};s.mu.Unlock()});if e==nil&&(len(r.Issues)==0||len(r.Instances)>0){if persistErr:=s.compareAndPersistInstances(&r.Instances);persistErr!=nil{r.Issues=append(r.Issues,ace.ScanIssue{Path:s.instanceStorePath,Error:persistErr.Error(),Category:"persistence"});s.logger.Error("保存 ACE 实例快照失败","scan_id",id,"path",s.instanceStorePath,"error",persistErr)}};if len(r.Issues)>0{s.logger.Warn("ACE 扫描存在未解决的问题，保留上次成功快照","scan_id",id,"issue_count",len(r.Issues));for _,issue:=range r.Issues{s.logger.Warn("ACE 扫描问题","scan_id",id,"category",issue.Category,"path",issue.Path,"error",issue.Error)}};for _,item:=range r.Instances{if item.SignatureStatus==ace.SignatureUnverified{s.logger.Warn("ACE 文件签名无法验证","scan_id",id,"path",item.Path,"detail",item.SignatureDetail)}else{s.logger.Debug("发现 ACE 候选实例","scan_id",id,"path",item.Path,"version",item.Version,"sha256",item.SHA256,"signature_status",item.SignatureStatus)}};s.mu.Lock();if t,ok:=s.scans[id];ok{t.status.Instances=r.Instances;t.status.Issues=r.Issues;t.status.ScannedDirectories=r.Progress.ScannedDirectories;t.status.FoundCandidates=len(r.Instances);switch{case errors.Is(e,context.Canceled):t.status.State="cancelled";case e!=nil:t.status.State="failed";t.status.Error=e.Error();default:t.status.State="completed"}};s.mu.Unlock();cancel();s.logger.Info("ACE 实例扫描已结束","scan_id",id,"state",scanState(e),"instances",len(r.Instances),"issues",len(r.Issues),"error",e)}();return id,nil}
func scanState(e error)string{if errors.Is(e,context.Canceled){return "cancelled"};if e!=nil{return "failed"};return "completed"}
func(s *Service)GetACEScanStatus(id string)(ACEScanStatus,error){
 s.mu.RLock()
 defer s.mu.RUnlock()
 t,ok:=s.scans[id]
 if !ok{return ACEScanStatus{},fmt.Errorf("扫描任务不存在或已过期")}
 status:=t.status
 status.Instances=append([]ace.Instance(nil),t.status.Instances...)
 status.Issues=append([]ace.ScanIssue(nil),t.status.Issues...)
 return status,nil
}
func(s *Service)CancelACEScan(id string)error{s.mu.RLock();t,ok:=s.scans[id];s.mu.RUnlock();if !ok{return fmt.Errorf("扫描任务不存在或已结束")};t.cancel();s.logger.Info("用户请求取消 ACE 实例扫描","scan_id",id);return nil}

// compareAndPersistInstances 将上次成功扫描结果与本次结果比较，并原子保存快照。
func(s *Service)compareAndPersistInstances(instances *[]ace.Instance)error{
 s.instanceMu.Lock()
 defer s.instanceMu.Unlock()
 previous:=map[string]ace.Instance{}
 data,err:=os.ReadFile(s.instanceStorePath)
 if err==nil{
  var saved []ace.Instance
  if decodeErr:=json.Unmarshal(data,&saved);decodeErr!=nil{return fmt.Errorf("解析历史实例快照失败: %w",decodeErr)}
  for _,item:=range saved{previous[strings.ToLower(filepath.Clean(item.Path))]=item}
 }else if !errors.Is(err,os.ErrNotExist){return fmt.Errorf("读取历史实例快照失败: %w",err)}
 for i:=range *instances{
  item:=&(*instances)[i]
  old,ok:=previous[strings.ToLower(filepath.Clean(item.Path))]
  switch{case !ok:item.Change="new";case old.SHA256!=item.SHA256:item.Change="modified";item.PreviousSHA256=old.SHA256;case old.SHA256==item.SHA256:item.Change="unchanged";item.ManuallyVerified=old.ManuallyVerified;item.VerifiedAt=old.VerifiedAt}
 }
 encoded,err:=json.MarshalIndent(*instances,"","  ")
 if err!=nil{return fmt.Errorf("编码实例快照失败: %w",err)}
 tmp:=s.instanceStorePath+".tmp"
 if err=os.WriteFile(tmp,encoded,0600);err!=nil{return fmt.Errorf("写入临时实例快照失败: %w",err)}
 if err=os.Rename(tmp,s.instanceStorePath);err!=nil{_ = os.Remove(tmp);return fmt.Errorf("替换实例快照失败: %w",err)}
 s.logger.Info("ACE 实例快照已保存","path",s.instanceStorePath,"instances",len(*instances))
 return nil
}

 
// SetACEInstanceVerification 记录用户对指定文件实例的人工核验状态；这不代表官方认证。
func(s *Service)SetACEInstanceVerification(path string,verified bool)error{
 s.instanceMu.Lock()
 defer s.instanceMu.Unlock()
 data,err:=os.ReadFile(s.instanceStorePath)
 if err!=nil{return fmt.Errorf("读取 ACE 实例快照失败: %w",err)}
 var items []ace.Instance
 if err=json.Unmarshal(data,&items);err!=nil{return fmt.Errorf("解析 ACE 实例快照失败: %w",err)}
 found:=false
 for i:=range items{
  if strings.EqualFold(filepath.Clean(items[i].Path),filepath.Clean(path)){
   if verified {
    file,openErr:=os.Open(items[i].Path)
    if openErr!=nil{return fmt.Errorf("打开实例文件以核对当前哈希失败: %w",openErr)}
    before,statErr:=file.Stat()
    if statErr!=nil{_ = file.Close();return fmt.Errorf("读取实例文件属性失败: %w",statErr)}
    if !before.Mode().IsRegular(){_ = file.Close();return fmt.Errorf("实例路径不再指向普通文件")}
    hash:=sha256.New()
    if _,copyErr:=io.Copy(hash,file);copyErr!=nil{_ = file.Close();return fmt.Errorf("重新计算实例 SHA-256 失败: %w",copyErr)}
    after,afterErr:=file.Stat()
    _ = file.Close()
    if afterErr!=nil{return fmt.Errorf("复查实例文件属性失败: %w",afterErr)}
    current,currentErr:=os.Stat(items[i].Path)
    if currentErr!=nil{return fmt.Errorf("复查实例路径失败: %w",currentErr)}
    if !os.SameFile(before,current)||before.Size()!=after.Size()||!before.ModTime().Equal(after.ModTime()){return fmt.Errorf("人工核验期间实例文件发生变化，请重新扫描")}
    if hex.EncodeToString(hash.Sum(nil))!=items[i].SHA256{return fmt.Errorf("实例文件 SHA-256 已变化，请重新扫描后再核验")}
    items[i].VerifiedAt=time.Now().UTC().Format(time.RFC3339Nano)
   } else { items[i].VerifiedAt="" }
   items[i].ManuallyVerified=verified
   found=true
   break
  }
 }
 if !found{return fmt.Errorf("实例不在最近一次成功扫描快照中: %s",path)}
 encoded,err:=json.MarshalIndent(items,"","  ")
 if err!=nil{return fmt.Errorf("编码 ACE 实例快照失败: %w",err)}
 tmp:=s.instanceStorePath+".tmp"
 if err=os.WriteFile(tmp,encoded,0600);err!=nil{return fmt.Errorf("写入临时 ACE 实例快照失败: %w",err)}
 if err=os.Rename(tmp,s.instanceStorePath);err!=nil{_ = os.Remove(tmp);return fmt.Errorf("替换 ACE 实例快照失败: %w",err)}
 s.logger.Info("ACE 实例人工核验状态已更新","path",path,"manually_verified",verified)
 return nil
}


// requireManuallyVerifiedACEInstance 确认进程映像路径属于用户人工核验过且哈希仍一致的 ACE 实例。
func(s *Service)requireManuallyVerifiedACEInstance(path string)error{
 s.instanceMu.Lock()
 defer s.instanceMu.Unlock()
 data,err:=os.ReadFile(s.instanceStorePath)
 if err!=nil{return fmt.Errorf("读取 ACE 实例快照失败，无法确认目标实例: %w",err)}
 var items []ace.Instance
 if err=json.Unmarshal(data,&items);err!=nil{return fmt.Errorf("解析 ACE 实例快照失败: %w",err)}
 for _,item:=range items{
  if !strings.EqualFold(filepath.Clean(item.Path),filepath.Clean(path)){continue}
  if !item.ManuallyVerified{return fmt.Errorf("目标 ACE 实例尚未人工核验，拒绝调整优先级")}
  file,openErr:=os.Open(item.Path)
  if openErr!=nil{return fmt.Errorf("打开已核验实例失败: %w",openErr)}
  before,statErr:=file.Stat()
  if statErr!=nil{_ = file.Close();return statErr}
  if !before.Mode().IsRegular(){_ = file.Close();return fmt.Errorf("已核验实例路径不再指向普通文件")}
  hash:=sha256.New()
  if _,copyErr:=io.Copy(hash,file);copyErr!=nil{_ = file.Close();return copyErr}
  after,afterErr:=file.Stat()
  _ = file.Close()
  if afterErr!=nil{return afterErr}
  current,currentErr:=os.Stat(item.Path)
  if currentErr!=nil{return currentErr}
  if !os.SameFile(before,current)||before.Size()!=after.Size()||!before.ModTime().Equal(after.ModTime()){return fmt.Errorf("目标 ACE 文件在核验后发生变化，请重新扫描并核验")}
  if hex.EncodeToString(hash.Sum(nil))!=item.SHA256{return fmt.Errorf("目标 ACE 文件哈希与人工核验记录不一致，请重新扫描")}
  return nil
 }
 return fmt.Errorf("进程映像路径不属于最近一次成功扫描的 ACE 候选实例")
}

