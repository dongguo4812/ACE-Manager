package main
import("context";"crypto/rand";"encoding/hex";"encoding/json";"errors";"fmt";"os";"path/filepath";"strings";"sync";"github.com/dongguo4812/ACE-Manager/internal/ace";"github.com/dongguo4812/ACE-Manager/internal/logging")
type LogSettings struct{RetentionDays int `json:"retentionDays"`;LogDirectory string `json:"logDirectory"`}
type appSettings struct{LogRetentionDays int `json:"logRetentionDays"`}
type ACEScanStatus struct{ID string `json:"id"`;State string `json:"state"`;CurrentPath string `json:"currentPath"`;ScannedDirectories int `json:"scannedDirectories"`;FoundCandidates int `json:"foundCandidates"`;Instances []ace.Instance `json:"instances"`;Issues []ace.ScanIssue `json:"issues"`;Error string `json:"error"`}
type scanTask struct{status ACEScanStatus;cancel context.CancelFunc}
type AppService struct{mu sync.RWMutex;instanceMu sync.Mutex;logger *logging.Logger;settings appSettings;settingsPath string;instanceStorePath string;scans map[string]*scanTask}
func newAppService(logger *logging.Logger,appDir string)(*AppService,error){if e:=os.MkdirAll(appDir,0700);e!=nil{return nil,fmt.Errorf("create application data directory: %w",e)};p:=filepath.Join(appDir,"settings.json");settings:=appSettings{LogRetentionDays:30};data,e:=os.ReadFile(p);switch{case e==nil:if x:=json.Unmarshal(data,&settings);x!=nil{logger.Warn("settings file is invalid; defaults will be used","path",p,"error",x);settings=appSettings{LogRetentionDays:30}};case errors.Is(e,os.ErrNotExist):logger.Info("settings file not found; using defaults","path",p);default:return nil,fmt.Errorf("read application settings: %w",e)};if settings.LogRetentionDays<0||settings.LogRetentionDays>3650{logger.Warn("configured log retention is out of range; resetting to default","value",settings.LogRetentionDays);settings.LogRetentionDays=30};if e:=logger.SetRetentionDays(settings.LogRetentionDays);e!=nil{return nil,fmt.Errorf("apply log retention setting: %w",e)};return &AppService{logger:logger,settings:settings,settingsPath:p,instanceStorePath:filepath.Join(appDir,"ace-instances.json"),scans:map[string]*scanTask{}},nil}
func(s *AppService)GetLogSettings()LogSettings{s.mu.RLock();defer s.mu.RUnlock();return LogSettings{s.settings.LogRetentionDays,s.logger.LogDir()}}
func(s *AppService)SetLogRetentionDays(days int)error{if days<0||days>3650{return fmt.Errorf("log retention must be between 0 and 3650 days")};s.mu.Lock();defer s.mu.Unlock();next:=appSettings{days};data,e:=json.MarshalIndent(next,"","  ");if e!=nil{return fmt.Errorf("encode application settings: %w",e)};tmp:=s.settingsPath+".tmp";if e=os.WriteFile(tmp,data,0600);e!=nil{return fmt.Errorf("write temporary settings file: %w",e)};if e=os.Rename(tmp,s.settingsPath);e!=nil{_ = os.Remove(tmp);return fmt.Errorf("replace application settings: %w",e)};if e=s.logger.SetRetentionDays(days);e!=nil{s.logger.Error("apply new log retention setting","days",days,"error",e);return fmt.Errorf("apply log retention: %w",e)};s.settings=next;s.logger.Info("log retention setting updated","retention_days",days);return nil}
func(s *AppService)StartACEScan(roots []string)(string,error){if len(roots)==0{roots=ace.DefaultScanRoots()};if len(roots)==0{return "",fmt.Errorf("没有可扫描的默认目录，请添加自定义目录")};var b [12]byte;if _,e:=rand.Read(b[:]);e!=nil{return "",fmt.Errorf("生成扫描任务编号失败：%w",e)};id:=hex.EncodeToString(b[:]);ctx,cancel:=context.WithCancel(context.Background());task:=&scanTask{status:ACEScanStatus{ID:id,State:"running",Instances:[]ace.Instance{},Issues:[]ace.ScanIssue{}}};s.mu.Lock();s.scans[id]=task;s.mu.Unlock();s.logger.Info("ACE 实例扫描已开始","scan_id",id,"roots",roots)
 go func(){r,e:=ace.ScanContext(ctx,roots,8,func(p ace.ScanProgress){s.mu.Lock();if t,ok:=s.scans[id];ok{t.status.CurrentPath=p.CurrentPath;t.status.ScannedDirectories=p.ScannedDirectories;t.status.FoundCandidates=p.FoundCandidates};s.mu.Unlock()});if e==nil&&len(r.Issues)==0{if persistErr:=s.compareAndPersistInstances(&r.Instances);persistErr!=nil{r.Issues=append(r.Issues,ace.ScanIssue{Path:s.instanceStorePath,Error:persistErr.Error(),Category:"persistence"});s.logger.Error("保存 ACE 实例快照失败","scan_id",id,"path",s.instanceStorePath,"error",persistErr)}};if len(r.Issues)>0{s.logger.Warn("ACE 扫描存在未解决的问题，保留上次成功快照","scan_id",id,"issue_count",len(r.Issues));for _,issue:=range r.Issues{s.logger.Warn("ACE 扫描问题","scan_id",id,"category",issue.Category,"path",issue.Path,"error",issue.Error)}};for _,item:=range r.Instances{if item.SignatureStatus==ace.SignatureUnverified{s.logger.Warn("ACE 文件签名无法验证","scan_id",id,"path",item.Path,"detail",item.SignatureDetail)}else{s.logger.Debug("发现 ACE 候选实例","scan_id",id,"path",item.Path,"version",item.Version,"sha256",item.SHA256,"signature_status",item.SignatureStatus)}};s.mu.Lock();if t,ok:=s.scans[id];ok{t.status.Instances=r.Instances;t.status.Issues=r.Issues;t.status.ScannedDirectories=r.Progress.ScannedDirectories;t.status.FoundCandidates=len(r.Instances);switch{case errors.Is(e,context.Canceled):t.status.State="cancelled";case e!=nil:t.status.State="failed";t.status.Error=e.Error();default:t.status.State="completed"}};s.mu.Unlock();cancel();s.logger.Info("ACE 实例扫描已结束","scan_id",id,"state",scanState(e),"instances",len(r.Instances),"issues",len(r.Issues),"error",e)}();return id,nil}
func scanState(e error)string{if errors.Is(e,context.Canceled){return "cancelled"};if e!=nil{return "failed"};return "completed"}
func(s *AppService)GetACEScanStatus(id string)(ACEScanStatus,error){s.mu.RLock();defer s.mu.RUnlock();t,ok:=s.scans[id];if !ok{return ACEScanStatus{},fmt.Errorf("扫描任务不存在或已过期")};return t.status,nil}
func(s *AppService)CancelACEScan(id string)error{s.mu.RLock();t,ok:=s.scans[id];s.mu.RUnlock();if !ok{return fmt.Errorf("扫描任务不存在或已结束")};t.cancel();s.logger.Info("用户请求取消 ACE 实例扫描","scan_id",id);return nil}

// compareAndPersistInstances 将上次成功扫描结果与本次结果比较，并原子保存快照。
func(s *AppService)compareAndPersistInstances(instances *[]ace.Instance)error{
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
  switch{case !ok:item.Change="new";case old.SHA256!=item.SHA256:item.Change="modified";item.PreviousSHA256=old.SHA256;default:item.Change="unchanged"}
 }
 encoded,err:=json.MarshalIndent(*instances,"","  ")
 if err!=nil{return fmt.Errorf("编码实例快照失败: %w",err)}
 tmp:=s.instanceStorePath+".tmp"
 if err=os.WriteFile(tmp,encoded,0600);err!=nil{return fmt.Errorf("写入临时实例快照失败: %w",err)}
 if err=os.Rename(tmp,s.instanceStorePath);err!=nil{_ = os.Remove(tmp);return fmt.Errorf("替换实例快照失败: %w",err)}
 s.logger.Info("ACE 实例快照已保存","path",s.instanceStorePath,"instances",len(*instances))
 return nil
}
