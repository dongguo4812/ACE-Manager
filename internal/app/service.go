package app
import("context";"crypto/rand";"crypto/sha256";"encoding/hex";"encoding/json";"errors";"fmt";"io";"net/http";"os";"path/filepath";"strconv";"strings";"sync";"time";"github.com/dongguo4812/ACE-Manager/internal/ace";"github.com/dongguo4812/ACE-Manager/internal/autostart";"github.com/dongguo4812/ACE-Manager/internal/elevation";"github.com/dongguo4812/ACE-Manager/internal/logging";"github.com/dongguo4812/ACE-Manager/internal/processwatch";"github.com/dongguo4812/ACE-Manager/internal/priority")
type UpdateInfo struct{CurrentVersion string `json:"currentVersion"`;HasRelease bool `json:"hasRelease"`;LatestVersion string `json:"latestVersion"`;ReleaseName string `json:"releaseName"`;ReleaseNotes string `json:"releaseNotes"`;ReleaseURL string `json:"releaseUrl"`;PublishedAt string `json:"publishedAt"`;UpdateAvailable bool `json:"updateAvailable"`;CurrentNewer bool `json:"currentNewer"`}
type LogSettings struct{RetentionDays int `json:"retentionDays"`;LogDirectory string `json:"logDirectory"`;AutoStartMonitor bool `json:"autoStartMonitor"`;LaunchAtLogin bool `json:"launchAtLogin"`;MinimizeToTray bool `json:"minimizeToTray"`}
type appSettings struct{LogRetentionDays int `json:"logRetentionDays"`;AutoStartMonitor bool `json:"autoStartMonitor"`;LaunchAtLogin bool `json:"launchAtLogin"`;MinimizeToTray bool `json:"minimizeToTray"`}
type ACEScanStatus struct{ID string `json:"id"`;State string `json:"state"`;CurrentPath string `json:"currentPath"`;ScannedDirectories int `json:"scannedDirectories"`;FoundCandidates int `json:"foundCandidates"`;Instances []ace.Instance `json:"instances"`;Issues []ace.ScanIssue `json:"issues"`;Error string `json:"error"`}
type scanTask struct{status ACEScanStatus;cancel context.CancelFunc}
type priorityRestoreRecord struct{PID uint32 `json:"pid"`;ProcessName string `json:"processName"`;ExecutablePath string `json:"executablePath"`;CreationTime100ns uint64 `json:"creationTime100ns"`;OriginalPriority uint32 `json:"originalPriority"`;AppliedPriority uint32 `json:"appliedPriority"`;AppliedAt string `json:"appliedAt"`}
type priorityPolicyRecord struct{ExecutablePath string `json:"executablePath"`;PriorityClass uint32 `json:"priorityClass"`;UpdatedAt string `json:"updatedAt"`}
type ProcessMonitorStatus struct{State string `json:"state"`;StartedAt string `json:"startedAt"`;Events []processwatch.Event `json:"events"`;ActiveProcesses []processwatch.Event `json:"activeProcesses"`;Error string `json:"error"`}
type Service struct{version string;mu sync.RWMutex;instanceMu sync.Mutex;monitorMu sync.RWMutex;priorityMu sync.Mutex;logger *logging.Logger;settings appSettings;settingsPath string;instanceStorePath string;priorityRestorePath string;priorityPolicyPath string;priorityRestore map[uint32]priorityRestoreRecord;priorityPolicies map[string]priorityPolicyRecord;scans map[string]*scanTask;processMonitor func();minimizeToTrayChanged func(bool);monitorStatus ProcessMonitorStatus}
func New(logger *logging.Logger,appDir,version string)(*Service,error){if e:=os.MkdirAll(appDir,0700);e!=nil{return nil,fmt.Errorf("create application data directory: %w",e)};p:=filepath.Join(appDir,"settings.json");settings:=appSettings{LogRetentionDays:30};data,e:=os.ReadFile(p);switch{case e==nil:if x:=json.Unmarshal(data,&settings);x!=nil{logger.Warn("settings file is invalid; defaults will be used","path",p,"error",x);settings=appSettings{LogRetentionDays:30}};case errors.Is(e,os.ErrNotExist):logger.Info("settings file not found; using defaults","path",p);default:return nil,fmt.Errorf("read application settings: %w",e)};if settings.LogRetentionDays<0||settings.LogRetentionDays>3650{logger.Warn("configured log retention is out of range; resetting to default","value",settings.LogRetentionDays);settings.LogRetentionDays=30};if e:=logger.SetRetentionDays(settings.LogRetentionDays);e!=nil{return nil,fmt.Errorf("apply log retention setting: %w",e)};service:=&Service{logger:logger,version:version,settings:settings,settingsPath:p,instanceStorePath:filepath.Join(appDir,"ace-instances.json"),priorityRestorePath:filepath.Join(appDir,"priority-restore.json"),priorityPolicyPath:filepath.Join(appDir,"priority-policies.json"),priorityRestore:map[uint32]priorityRestoreRecord{},priorityPolicies:map[string]priorityPolicyRecord{},scans:map[string]*scanTask{},monitorStatus:ProcessMonitorStatus{State:"stopped",Events:[]processwatch.Event{},ActiveProcesses:[]processwatch.Event{}}};if restoreErr:=service.restorePersistedPriorities();restoreErr!=nil{logger.Warn("读取上次进程优先级记录失败","error",restoreErr)};if policyErr:=service.restorePersistedPriorityPolicies();policyErr!=nil{logger.Warn("读取持久化进程优先级设置失败","error",policyErr)};return service,nil}
// GetAppVersion 返回当前桌面程序版本。
func(s *Service)GetAppVersion()string{return s.version}

// CheckForUpdates 从 GitHub Releases 查询最新正式版本；不下载或替换本地程序。
func(s *Service)CheckForUpdates()(UpdateInfo,error){
 info:=UpdateInfo{CurrentVersion:s.version}
 ctx,cancel:=context.WithTimeout(context.Background(),12*time.Second);defer cancel()
 req,err:=http.NewRequestWithContext(ctx,http.MethodGet,"https://api.github.com/repos/dongguo4812/ACE-Manager/releases/latest",nil)
 if err!=nil{return info,fmt.Errorf("创建版本检查请求失败: %w",err)}
 req.Header.Set("Accept","application/vnd.github+json")
 req.Header.Set("User-Agent","ACE-Manager-Version-Checker")
 req.Header.Set("X-GitHub-Api-Version","2022-11-28")
 resp,err:=(&http.Client{Timeout:12*time.Second}).Do(req)
 if err!=nil{return info,fmt.Errorf("连接 GitHub 检查更新失败: %w",err)}
 defer resp.Body.Close()
 if resp.StatusCode==http.StatusNotFound{return info,nil}
 if resp.StatusCode!=http.StatusOK{return info,fmt.Errorf("GitHub 版本服务返回 HTTP %d",resp.StatusCode)}
 var release struct{TagName string `json:"tag_name"`;Name string `json:"name"`;Body string `json:"body"`;HTMLURL string `json:"html_url"`;PublishedAt string `json:"published_at"`;Draft bool `json:"draft"`;Prerelease bool `json:"prerelease"`}
 if err:=json.NewDecoder(io.LimitReader(resp.Body,2<<20)).Decode(&release);err!=nil{return info,fmt.Errorf("解析 GitHub 版本信息失败: %w",err)}
 if release.Draft||release.Prerelease||strings.TrimSpace(release.TagName)==""{return info,nil}
 info.HasRelease=true
 info.LatestVersion=strings.TrimSpace(release.TagName)
 info.ReleaseName=release.Name
 if info.ReleaseName==""{info.ReleaseName=info.LatestVersion}
 info.ReleaseNotes=release.Body
 notes:=[]rune(info.ReleaseNotes);if len(notes)>12000{info.ReleaseNotes=string(notes[:12000])+"\n\n（更新说明过长，已截断）"}
 info.ReleaseURL=release.HTMLURL
 info.PublishedAt=release.PublishedAt
 versionOrder:=compareAppVersions(info.LatestVersion,s.version)
 info.UpdateAvailable=versionOrder>0
 info.CurrentNewer=versionOrder<0
 s.logger.Info("版本检查完成","current_version",s.version,"latest_version",info.LatestVersion,"update_available",info.UpdateAvailable)
 return info,nil
}

func compareAppVersions(left,right string)int{
 parse:=func(value string)([]int,string,bool){
  value=strings.TrimSpace(strings.TrimPrefix(value,"v"))
  value=strings.SplitN(value,"+",2)[0]
  core,pre,hasPre:=strings.Cut(value,"-")
  parts:=strings.Split(core,".")
  if len(parts)==0||len(parts)>3{return nil,"",false}
  nums:=make([]int,3)
  for i,part:=range parts{n,err:=strconv.Atoi(part);if err!=nil||n<0{return nil,"",false};nums[i]=n}
  if !hasPre{pre=""}
  return nums,pre,true
 }
 a,ap,aok:=parse(left);b,bp,bok:=parse(right)
 if !aok||!bok{if left>right{return 1};if left<right{return -1};return 0}
 for i:=range a{if a[i]>b[i]{return 1};if a[i]<b[i]{return -1}}
 if ap==""&&bp!=""{return 1};if ap!=""&&bp==""{return -1}
 if ap>bp{return 1};if ap<bp{return -1};return 0
}

func(s *Service)GetLogSettings()LogSettings{s.mu.RLock();defer s.mu.RUnlock();return LogSettings{RetentionDays:s.settings.LogRetentionDays,LogDirectory:s.logger.LogDir(),AutoStartMonitor:s.settings.AutoStartMonitor,LaunchAtLogin:s.settings.LaunchAtLogin,MinimizeToTray:s.settings.MinimizeToTray}}
func(s *Service)SetLogRetentionDays(days int)error{if days<0||days>3650{return fmt.Errorf("log retention must be between 0 and 3650 days")};s.mu.Lock();defer s.mu.Unlock();next:=s.settings;next.LogRetentionDays=days;data,e:=json.MarshalIndent(next,"","  ");if e!=nil{return fmt.Errorf("encode application settings: %w",e)};tmp:=s.settingsPath+".tmp";if e=os.WriteFile(tmp,data,0600);e!=nil{return fmt.Errorf("write temporary settings file: %w",e)};if e=os.Rename(tmp,s.settingsPath);e!=nil{_ = os.Remove(tmp);return fmt.Errorf("replace application settings: %w",e)};if e=s.logger.SetRetentionDays(days);e!=nil{s.logger.Error("apply new log retention setting","days",days,"error",e);return fmt.Errorf("apply log retention: %w",e)};s.settings=next;s.logger.Info("log retention setting updated","retention_days",days);return nil}

// SetMonitorAutoStart 保存是否在应用启动时自动开启进程监控。
func(s *Service)SetMonitorAutoStart(enabled bool)error{
 s.mu.Lock()
 defer s.mu.Unlock()
 next:=s.settings
 next.AutoStartMonitor=enabled
 data,err:=json.MarshalIndent(next,"","  ")
 if err!=nil{return fmt.Errorf("encode application settings: %w",err)}
 tmp:=s.settingsPath+".tmp"
 if err=os.WriteFile(tmp,data,0600);err!=nil{return fmt.Errorf("write temporary settings file: %w",err)}
 if err=os.Rename(tmp,s.settingsPath);err!=nil{_ = os.Remove(tmp);return fmt.Errorf("replace application settings: %w",err)}
 s.settings=next
 s.logger.Info("进程监控自动启动设置已更新","enabled",enabled)
 return nil
}

 // SetLaunchAtLogin 配置当前 Windows 用户登录时启动 ACE Manager。
func(s *Service)SetLaunchAtLogin(enabled bool)error{
 s.mu.Lock()
 defer s.mu.Unlock()
 if err:=autostart.SetLaunchAtLogin(enabled);err!=nil{return err}
 next:=s.settings
 next.LaunchAtLogin=enabled
 data,err:=json.MarshalIndent(next,"","  ")
 if err!=nil{_ = autostart.SetLaunchAtLogin(s.settings.LaunchAtLogin);return fmt.Errorf("encode application settings: %w",err)}
 tmp:=s.settingsPath+".tmp"
 if err=os.WriteFile(tmp,data,0600);err!=nil{_ = autostart.SetLaunchAtLogin(s.settings.LaunchAtLogin);return fmt.Errorf("write temporary settings file: %w",err)}
 if err=os.Rename(tmp,s.settingsPath);err!=nil{_ = os.Remove(tmp);_ = autostart.SetLaunchAtLogin(s.settings.LaunchAtLogin);return fmt.Errorf("replace application settings: %w",err)}
 s.settings=next
 s.logger.Info("开机自启动设置已更新","enabled",enabled)
 return nil
}

// SetMinimizeToTray 保存最小化到系统托盘设置，并立即更新窗口行为。
func(s *Service)SetMinimizeToTray(enabled bool)error{
 s.mu.Lock()
 next:=s.settings
 next.MinimizeToTray=enabled
 data,err:=json.MarshalIndent(next,"","  ")
 if err!=nil{s.mu.Unlock();return fmt.Errorf("encode application settings: %w",err)}
 tmp:=s.settingsPath+".tmp"
 if err=os.WriteFile(tmp,data,0600);err!=nil{s.mu.Unlock();return fmt.Errorf("write temporary settings file: %w",err)}
 if err=os.Rename(tmp,s.settingsPath);err!=nil{_ = os.Remove(tmp);s.mu.Unlock();return fmt.Errorf("replace application settings: %w",err)}
 s.settings=next
 changed:=s.minimizeToTrayChanged
 s.mu.Unlock()
 if changed!=nil{changed(enabled)}
 s.logger.Info("最小化到系统托盘设置已更新","enabled",enabled)
 return nil
}

func(s *Service)StartACEScan(roots []string)(string,error){if len(roots)==0{roots=ace.DefaultScanRoots()};if len(roots)==0{return "",fmt.Errorf("没有可扫描的默认目录，请添加自定义目录")};var b [12]byte;if _,e:=rand.Read(b[:]);e!=nil{return "",fmt.Errorf("生成扫描任务编号失败：%w",e)};id:=hex.EncodeToString(b[:]);ctx,cancel:=context.WithCancel(context.Background());task:=&scanTask{status:ACEScanStatus{ID:id,State:"running",Instances:[]ace.Instance{},Issues:[]ace.ScanIssue{}}};s.mu.Lock();for oldID,oldTask:=range s.scans{if oldTask.status.State!="running"{delete(s.scans,oldID)}};s.scans[id]=task;s.mu.Unlock();s.logger.Info("ACE 实例扫描已开始","scan_id",id,"roots",roots)
 go func(){r,e:=ace.ScanContext(ctx,roots,8,func(p ace.ScanProgress){s.mu.Lock();if t,ok:=s.scans[id];ok{t.status.CurrentPath=p.CurrentPath;t.status.ScannedDirectories=p.ScannedDirectories;t.status.FoundCandidates=p.FoundCandidates};s.mu.Unlock()});if e==nil&&(len(r.Issues)==0||len(r.Instances)>0){if persistErr:=s.compareAndPersistInstances(&r.Instances);persistErr!=nil{r.Issues=append(r.Issues,ace.ScanIssue{Path:s.instanceStorePath,Error:persistErr.Error(),Category:"persistence"});s.logger.Error("保存 ACE 实例快照失败","scan_id",id,"path",s.instanceStorePath,"error",persistErr)}};if len(r.Issues)>0{s.logger.Warn("ACE 扫描存在未解决的问题，保留上次成功快照","scan_id",id,"issue_count",len(r.Issues));for _,issue:=range r.Issues{s.logger.Warn("ACE 扫描问题","scan_id",id,"category",issue.Category,"path",issue.Path,"error",issue.Error)}};for _,item:=range r.Instances{if item.SignatureStatus==ace.SignatureUnverified{s.logger.Warn("ACE 文件签名无法验证","scan_id",id,"path",item.Path,"detail",item.SignatureDetail)}else{s.logger.Debug("发现 ACE 候选实例","scan_id",id,"path",item.Path,"version",item.Version,"sha256",item.SHA256,"signature_status",item.SignatureStatus)}};s.mu.Lock();if t,ok:=s.scans[id];ok{t.status.Instances=r.Instances;t.status.Issues=r.Issues;t.status.ScannedDirectories=r.Progress.ScannedDirectories;t.status.FoundCandidates=len(r.Instances);switch{case errors.Is(e,context.Canceled):t.status.State="cancelled";case e!=nil:t.status.State="failed";t.status.Error=e.Error();default:t.status.State="completed"}};s.mu.Unlock();cancel();s.logger.Info("ACE 实例扫描已结束","scan_id",id,"state",scanState(e),"instances",len(r.Instances),"issues",len(r.Issues),"error",e)}();return id,nil}
func scanState(e error)string{if errors.Is(e,context.Canceled){return "cancelled"};if e!=nil{return "failed"};return "completed"}
func(s *Service)GetACEScanStatus(id string)(ACEScanStatus,error){s.mu.RLock();defer s.mu.RUnlock();t,ok:=s.scans[id];if !ok{return ACEScanStatus{},fmt.Errorf("扫描任务不存在或已过期")};return t.status,nil}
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

 
// StartProcessMonitor 启动 Windows WMI 进程生命周期观察。
func(s *Service)StartProcessMonitor()error{
 s.monitorMu.Lock()
 if s.processMonitor!=nil{s.monitorMu.Unlock();return fmt.Errorf("进程监控已经启动")}
 s.monitorStatus=ProcessMonitorStatus{State:"starting",StartedAt:time.Now().UTC().Format(time.RFC3339Nano),Events:[]processwatch.Event{},ActiveProcesses:[]processwatch.Event{}}
 s.monitorMu.Unlock()
 monitor,err:=elevation.StartProcessMonitor(context.Background(),func(event processwatch.Event){
  if event.Type=="diagnostic"{if event.ProcessName=="ACE-AutoStart"{if strings.Contains(event.Detail,"失败")||strings.Contains(event.Detail,"无法定位"){s.logger.Warn("游戏盘 ACE 自动启动异常","detail",event.Detail)}else{s.logger.Info("游戏盘 ACE 自动启动状态","detail",event.Detail)}}else{s.logger.Warn("进程监控诊断信息","detail",event.Detail)};return}
  if event.Type=="ready"{
  s.monitorMu.Lock();s.monitorStatus.State="running";s.monitorMu.Unlock()
  s.logger.Info("WMI 进程监听订阅已就绪","listener_pid",event.ProcessID)
  return
  }
  s.monitorMu.Lock()
  s.monitorStatus.Events=append(s.monitorStatus.Events,event)
  if len(s.monitorStatus.Events)>1000{s.monitorStatus.Events=append([]processwatch.Event(nil),s.monitorStatus.Events[len(s.monitorStatus.Events)-1000:]...)}
  applyProcessEvent(&s.monitorStatus,event)
  s.monitorMu.Unlock()
  if event.Type=="stop" { s.cleanupExitedPriorityRecord(event) } else if event.Type=="start"||event.Type=="snapshot" { go s.applyPersistedPriorityPolicy(event) }
  s.logger.Info("捕获进程生命周期事件","event_type",event.Type,"process_name",event.ProcessName,"pid",event.ProcessID,"parent_pid",event.ParentProcessID,"path",event.ExecutablePath,"timestamp",event.Timestamp)
 },func(watchErr error){
  s.monitorMu.Lock();s.monitorStatus.Error=watchErr.Error();s.monitorStatus.State="error";s.monitorMu.Unlock()
  s.logger.Error("进程监听器异常","error",watchErr)
 })
 if err!=nil{s.monitorMu.Lock();s.monitorStatus.State="error";s.monitorStatus.Error=err.Error();s.monitorMu.Unlock();s.logger.Error("启动进程监控失败","error",err);return err}
 s.monitorMu.Lock();s.processMonitor=monitor;s.monitorMu.Unlock()
 s.logger.Info("进程生命周期监控已启动","mechanism","WMI Win32_ProcessStartTrace/StopTrace")
 return nil
}

// GetProcessMonitorStatus 返回监听状态和最近的进程事件。
func(s *Service)GetProcessMonitorStatus()ProcessMonitorStatus{
 s.monitorMu.RLock();defer s.monitorMu.RUnlock()
 status:=s.monitorStatus
 status.Events=append([]processwatch.Event(nil),s.monitorStatus.Events...)
 status.ActiveProcesses=append([]processwatch.Event(nil),s.monitorStatus.ActiveProcesses...)
 return status
}

// StopProcessMonitor 停止监听并等待隐藏的 PowerShell 订阅进程退出。
func(s *Service)StopProcessMonitor()error{
 s.monitorMu.Lock();monitor:=s.processMonitor
 if monitor==nil{s.monitorStatus.State="stopped";s.monitorStatus.ActiveProcesses=[]processwatch.Event{};s.monitorMu.Unlock();return nil}
 s.monitorStatus.State="stopping";s.monitorMu.Unlock()
 monitor()
 s.monitorMu.Lock();s.processMonitor=nil;s.monitorStatus.State="stopped";s.monitorStatus.ActiveProcesses=[]processwatch.Event{};s.monitorMu.Unlock()
 s.logger.Info("进程生命周期监控已停止")
 return nil
}

// Close 在桌面应用退出时停止所有后台任务。
func(s *Service)Close(){
 s.mu.Lock();for _,task:=range s.scans{task.cancel()};s.mu.Unlock()
 if err:=s.StopProcessMonitor();err!=nil{s.logger.Error("关闭进程监控失败","error",err)}
 s.logger.Info("保留已保存的 ACE 进程优先级策略；应用退出时不会恢复系统优先级")
 elevation.Close()
 s.logger.Info("应用后台任务已清理")
}


// applyProcessEvent 以 PID 和进程名关联快照、启动与退出事件，避免退出事件误删已复用 PID 的其他进程。
func applyProcessEvent(status *ProcessMonitorStatus,event processwatch.Event){
 switch event.Type {
 case "start","snapshot":
  for i,active:=range status.ActiveProcesses {
   if active.ProcessID==event.ProcessID { status.ActiveProcesses[i]=event; return }
  }
  status.ActiveProcesses=append(status.ActiveProcesses,event)
 case "stop":
  for i:=len(status.ActiveProcesses)-1;i>=0;i-- {
   active:=status.ActiveProcesses[i]
   if active.ProcessID==event.ProcessID && strings.EqualFold(active.ProcessName,event.ProcessName) {
    activeAt,activeErr:=time.Parse(time.RFC3339Nano,active.Timestamp)
    stopAt,stopErr:=time.Parse(time.RFC3339Nano,event.Timestamp)
    if activeErr==nil&&stopErr==nil&&stopAt.Before(activeAt){return}
    status.ActiveProcesses=append(status.ActiveProcesses[:i],status.ActiveProcesses[i+1:]...)
    return
   }
  }
 }
}


// cleanupExitedPriorityRecord 清理已退出进程的持久化优先级恢复记录，不触发 UAC。
func(s *Service)cleanupExitedPriorityRecord(event processwatch.Event){
 stoppedAt,err:=time.Parse(time.RFC3339Nano,event.Timestamp)
 if err!=nil{return}
 s.monitorMu.RLock()
 for _,active:=range s.monitorStatus.ActiveProcesses{
  if active.ProcessID==event.ProcessID&&strings.EqualFold(active.ProcessName,event.ProcessName){
   activeAt,parseErr:=time.Parse(time.RFC3339Nano,active.Timestamp)
   if parseErr==nil&&activeAt.After(stoppedAt){s.monitorMu.RUnlock();return}
  }
 }
 s.monitorMu.RUnlock()
 s.priorityMu.Lock()
 defer s.priorityMu.Unlock()
 record,ok:=s.priorityRestore[event.ProcessID]
 if !ok||!strings.EqualFold(record.ProcessName,event.ProcessName){return}
 appliedAt,err:=time.Parse(time.RFC3339Nano,record.AppliedAt)
 if err!=nil||stoppedAt.Before(appliedAt){return}
 delete(s.priorityRestore,event.ProcessID)
 if err=s.persistPriorityRecordsLocked();err!=nil{
  s.priorityRestore[event.ProcessID]=record
  s.logger.Error("清理已退出进程的优先级恢复记录失败","pid",event.ProcessID,"error",err)
  return
 }
 s.logger.Info("已清理退出进程的优先级恢复记录","pid",event.ProcessID,"process_name",event.ProcessName)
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


type ACEProcessPriority struct {
 ProcessName string `json:"processName"`
 ProcessID uint32 `json:"processId"`
 PriorityClass uint32 `json:"priorityClass"`
 PriorityManaged bool `json:"priorityManaged"`
 Error string `json:"error"`
}

func(s *Service)removeConfirmedExitedProcess(target processwatch.Event) {
 s.monitorMu.Lock()
 found := false
 for _, active := range s.monitorStatus.ActiveProcesses {
  if active.ProcessID == target.ProcessID && strings.EqualFold(active.ProcessName, target.ProcessName) {
   activeAt, activeErr := time.Parse(time.RFC3339Nano, active.Timestamp)
   targetAt, targetErr := time.Parse(time.RFC3339Nano, target.Timestamp)
   if activeErr == nil && targetErr == nil && activeAt.After(targetAt) { s.monitorMu.Unlock(); return }
   found = true
   break
  }
 }
 if found {
  stopped := target
  stopped.Type = "stop"
  stopped.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
  applyProcessEvent(&s.monitorStatus, stopped)
  s.monitorStatus.Events = append(s.monitorStatus.Events, stopped)
  if len(s.monitorStatus.Events) > 1000 { s.monitorStatus.Events = append([]processwatch.Event(nil), s.monitorStatus.Events[len(s.monitorStatus.Events)-1000:]...) }
 }
 s.monitorMu.Unlock()
 if found { s.cleanupExitedPriorityRecord(processwatch.Event{Type:"stop", ProcessID:target.ProcessID, ProcessName:target.ProcessName, Timestamp:time.Now().UTC().Format(time.RFC3339Nano)}) }
}

// GetACEProcessPriorities returns only current ACE process priority states; it does not collect performance data.
func(s *Service)GetACEProcessPriorities()([]ACEProcessPriority,error){
 s.monitorMu.RLock()
 if s.monitorStatus.State!="running" { s.monitorMu.RUnlock(); return nil,fmt.Errorf("请先启动进程监控") }
 active:=append([]processwatch.Event(nil),s.monitorStatus.ActiveProcesses...)
 s.monitorMu.RUnlock()
 results:=make([]ACEProcessPriority,0,2)
 seen:=map[uint32]bool{}
 for _,event:=range active {
  name:=strings.ToLower(event.ProcessName)
  if (name!="sguard64.exe"&&name!="sguardsvc64.exe")||seen[event.ProcessID] { continue }
  seen[event.ProcessID]=true
  item:=ACEProcessPriority{ProcessName:event.ProcessName,ProcessID:event.ProcessID}
  state,err:=elevation.ReadPriority(event.ProcessID)
  if err!=nil { item.Error=err.Error() } else if event.ExecutablePath!=""&&state.ExecutablePath!=""&&!strings.EqualFold(filepath.Clean(event.ExecutablePath),filepath.Clean(state.ExecutablePath)) {
   item.Error="进程实际映像路径与监控记录不一致，已忽略优先级状态"
  } else {
   item.PriorityClass=state.PriorityClass
   s.priorityMu.Lock()
   record,managed:=s.priorityRestore[event.ProcessID]
   item.PriorityManaged=managed&&record.CreationTime100ns==state.CreationTime100ns&&record.AppliedPriority==state.PriorityClass
   s.priorityMu.Unlock()
  }
  results=append(results,item)
 }
 return results,nil
}

func(s *Service)persistPriorityRecordsLocked()error{
 data,err:=json.MarshalIndent(s.priorityRestore,"","  ")
 if err!=nil{return fmt.Errorf("编码优先级恢复记录失败: %w",err)}
 tmp:=s.priorityRestorePath+".tmp"
 if err=os.WriteFile(tmp,data,0600);err!=nil{return fmt.Errorf("写入优先级恢复记录失败: %w",err)}
 if err=os.Rename(tmp,s.priorityRestorePath);err!=nil{_ = os.Remove(tmp);return fmt.Errorf("保存优先级恢复记录失败: %w",err)}
 return nil
}

// priorityPolicyKey 使用完整映像路径作为持久策略键，避免 PID 重启变化导致设置丢失。
func priorityPolicyKey(path string)string{return strings.ToLower(filepath.Clean(strings.TrimSpace(path)))}
func(s *Service)persistPriorityPoliciesLocked()error{
 data,err:=json.MarshalIndent(s.priorityPolicies,"","  ");if err!=nil{return fmt.Errorf("编码持久化优先级设置失败: %w",err)}
 tmp:=s.priorityPolicyPath+".tmp";if err=os.WriteFile(tmp,data,0600);err!=nil{return fmt.Errorf("写入持久化优先级设置失败: %w",err)}
 if err=os.Rename(tmp,s.priorityPolicyPath);err!=nil{_ = os.Remove(tmp);return fmt.Errorf("保存持久化优先级设置失败: %w",err)};return nil
}
func(s *Service)restorePersistedPriorityPolicies()error{
 data,err:=os.ReadFile(s.priorityPolicyPath);if errors.Is(err,os.ErrNotExist){return nil};if err!=nil{return err}
 if err=json.Unmarshal(data,&s.priorityPolicies);err!=nil{return fmt.Errorf("解析持久化优先级设置失败: %w",err)}
 if s.priorityPolicies==nil{s.priorityPolicies=map[string]priorityPolicyRecord{}};return nil
}
func(s *Service)applyPersistedPriorityPolicy(event processwatch.Event){
 if !strings.EqualFold(event.ProcessName,"SGuard64.exe")||event.ProcessID==0||strings.TrimSpace(event.ExecutablePath)==""{return}
 key:=priorityPolicyKey(event.ExecutablePath);s.priorityMu.Lock();defer s.priorityMu.Unlock()
 policy,ok:=s.priorityPolicies[key];if !ok||policy.PriorityClass!=priority.PriorityIdle{return}
 if err:=s.requireManuallyVerifiedACEInstance(event.ExecutablePath);err!=nil{s.logger.Warn("跳过自动应用 ACE 优先级：实例核验未通过","pid",event.ProcessID,"path",event.ExecutablePath,"error",err);return}
 state,err:=elevation.ReadPriority(event.ProcessID);if err!=nil{s.logger.Warn("自动应用 ACE 优先级失败：读取当前值失败","pid",event.ProcessID,"error",err);return}
 if state.ExecutablePath==""||!strings.EqualFold(filepath.Clean(state.ExecutablePath),filepath.Clean(event.ExecutablePath)){s.logger.Warn("跳过自动应用 ACE 优先级：映像路径不匹配","pid",event.ProcessID);return}
 if state.PriorityClass!=policy.PriorityClass{
  if state.PriorityClass!=priority.PriorityNormal&&state.PriorityClass!=priority.PriorityAboveNormal&&state.PriorityClass!=priority.PriorityBelowNormal{s.logger.Warn("跳过自动应用 ACE 优先级：当前为特殊优先级","pid",event.ProcessID,"priority",state.PriorityClass);return}
  if err=elevation.SetPriorityClass(event.ProcessID,state.CreationTime100ns,policy.PriorityClass);err!=nil{s.logger.Warn("自动应用 ACE 低（IDLE）优先级失败","pid",event.ProcessID,"error",err);return}
 }
 s.priorityRestore[event.ProcessID]=priorityRestoreRecord{PID:event.ProcessID,ProcessName:event.ProcessName,ExecutablePath:event.ExecutablePath,CreationTime100ns:state.CreationTime100ns,OriginalPriority:state.PriorityClass,AppliedPriority:policy.PriorityClass,AppliedAt:time.Now().UTC().Format(time.RFC3339Nano)}
 if err=s.persistPriorityRecordsLocked();err!=nil{s.logger.Error("保存自动应用优先级的进程记录失败","pid",event.ProcessID,"error",err)}
 s.logger.Info("已自动重新应用持久化 ACE 进程优先级","pid",event.ProcessID,"path",event.ExecutablePath,"priority",policy.PriorityClass)
}
// ApplyACEProcessPriority 仅对监控中确认的 ACE 进程应用低（IDLE）优先级，并先持久化原值以便恢复。
func(s *Service)ApplyACEProcessPriority(pid uint32)error{
 s.monitorMu.RLock()
 allowed:=s.monitorStatus.State=="running"
 var target processwatch.Event
 for _,event:=range s.monitorStatus.ActiveProcesses{if event.ProcessID==pid&&(strings.EqualFold(event.ProcessName,"SGuard64.exe")||strings.EqualFold(event.ProcessName,"SGuardSvc64.exe")){target=event;break}}
 s.monitorMu.RUnlock()
 if !allowed{return fmt.Errorf("请先启动进程监控")}
 if target.ProcessID==0||!strings.EqualFold(target.ProcessName,"SGuard64.exe"){return fmt.Errorf("仅允许调整当前监控到的 SGuard64.exe 进程")}
 if strings.TrimSpace(target.ExecutablePath)==""{return fmt.Errorf("无法读取进程映像路径，拒绝调整未知实例")}
 if err:=s.requireManuallyVerifiedACEInstance(target.ExecutablePath);err!=nil{return err}
 s.priorityMu.Lock()
 defer s.priorityMu.Unlock()
 state,err:=elevation.ReadPriority(pid)
 if err!=nil{return err}
 if record,ok:=s.priorityRestore[pid];ok&&record.CreationTime100ns==state.CreationTime100ns {
  if state.PriorityClass==record.AppliedPriority{return fmt.Errorf("该进程已经由 ACE Manager 设置为低（IDLE）优先级")}
  return fmt.Errorf("该进程已有 ACE Manager 优先级调整记录，请先恢复原优先级")
 }
 if state.ExecutablePath==""||!strings.EqualFold(filepath.Clean(state.ExecutablePath),filepath.Clean(target.ExecutablePath)){return fmt.Errorf("进程实际映像路径与已核验实例不一致，拒绝调整")}
 if state.PriorityClass==priority.PriorityIdle{return fmt.Errorf("进程已经处于低优先级（低），无需重复调整")}
 if state.PriorityClass!=priority.PriorityNormal&&state.PriorityClass!=priority.PriorityAboveNormal&&state.PriorityClass!=priority.PriorityBelowNormal{return fmt.Errorf("当前进程优先级不属于正常、高于正常或低于正常等级，为避免改变特殊优先级，拒绝自动调整")}
 record:=priorityRestoreRecord{PID:pid,ProcessName:target.ProcessName,ExecutablePath:target.ExecutablePath,CreationTime100ns:state.CreationTime100ns,OriginalPriority:state.PriorityClass,AppliedPriority:priority.PriorityIdle,AppliedAt:time.Now().UTC().Format(time.RFC3339Nano)}
 s.priorityRestore[pid]=record
 if err=s.persistPriorityRecordsLocked();err!=nil{delete(s.priorityRestore,pid);return err}
 if err=elevation.SetPriorityClass(pid,state.CreationTime100ns,record.AppliedPriority);err!=nil{delete(s.priorityRestore,pid);_ = s.persistPriorityRecordsLocked();return err}
 policyKey:=priorityPolicyKey(target.ExecutablePath)
 s.priorityPolicies[policyKey]=priorityPolicyRecord{ExecutablePath:target.ExecutablePath,PriorityClass:priority.PriorityIdle,UpdatedAt:time.Now().UTC().Format(time.RFC3339Nano)}
 if err=s.persistPriorityPoliciesLocked();err!=nil{delete(s.priorityPolicies,policyKey);delete(s.priorityRestore,pid);_ = s.persistPriorityRecordsLocked();return fmt.Errorf("优先级已调整，但保存重启后自动应用设置失败: %w",err)}
 s.logger.Warn("已按用户请求调整 ACE 进程优先级，并保存为持久策略","process_name",target.ProcessName,"pid",pid,"original_priority",state.PriorityClass,"applied_priority",record.AppliedPriority)
 return nil
}

// restorePriorityLocked 只在进程身份未变且当前值仍是本工具设置值时恢复，避免覆盖其他程序的后续修改。
func(s *Service)restorePriorityLocked(pid uint32)error{
	return s.restorePriorityLockedWithMode(pid, false)
}

func(s *Service)restorePriorityLockedWithMode(pid uint32, noPrompt bool)error{
	record,ok:=s.priorityRestore[pid]
	if !ok{return nil}
	var state priority.PriorityState
	var err error
	if noPrompt {
		state,err=elevation.ReadPriorityIfConnected(pid)
	} else {
		state,err=elevation.ReadPriority(pid)
	}
	if err!=nil{return fmt.Errorf("读取待恢复进程优先级失败，恢复记录将保留以便下次重试: %w",err)}
	if state.CreationTime100ns!=record.CreationTime100ns{
		delete(s.priorityRestore,pid)
		_ = s.persistPriorityRecordsLocked()
		s.logger.Warn("跳过优先级恢复：PID 已被其他进程复用","pid",pid)
		return nil
	}
	if state.PriorityClass==record.AppliedPriority{
		if noPrompt {
			err=elevation.RestorePriorityClass(pid,record.CreationTime100ns,record.OriginalPriority)
		} else {
			err=elevation.SetPriorityClass(pid,record.CreationTime100ns,record.OriginalPriority)
		}
		if err!=nil{return err}
	}else{
		s.logger.Warn("跳过优先级恢复：当前值已被外部修改","pid",pid,"current_priority",state.PriorityClass)
	}
	delete(s.priorityRestore,pid)
	if err=s.persistPriorityRecordsLocked();err!=nil{return err}
	s.logger.Info("ACE 进程优先级恢复处理完成","pid",pid,"process_name",record.ProcessName)
	return nil
}


func(s *Service)RestoreACEProcessPriority(pid uint32)error{
 s.priorityMu.Lock();defer s.priorityMu.Unlock()
 record,ok:=s.priorityRestore[pid];if !ok{return fmt.Errorf("没有可恢复的 ACE Manager 优先级记录")}
 if err:=s.restorePriorityLocked(pid);err!=nil{return err}
 key:=priorityPolicyKey(record.ExecutablePath);delete(s.priorityPolicies,key)
 if err:=s.persistPriorityPoliciesLocked();err!=nil{return fmt.Errorf("当前进程已恢复，但删除持久化优先级设置失败: %w",err)}
 s.logger.Info("已恢复原优先级并取消该 ACE 实例的重启后自动应用策略","path",record.ExecutablePath);return nil
}

func(s *Service)restoreAllACEProcessPriorities()error{
 s.priorityMu.Lock()
 defer s.priorityMu.Unlock()
 var firstErr error
 for pid:=range s.priorityRestore{if err:=s.restorePriorityLockedWithMode(pid,true);err!=nil&&firstErr==nil{firstErr=err}}
 return firstErr
}

func(s *Service)restorePersistedPriorities()error{
 s.priorityMu.Lock()
 defer s.priorityMu.Unlock()
 data,err:=os.ReadFile(s.priorityRestorePath)
 if errors.Is(err,os.ErrNotExist){return nil}
 if err!=nil{return err}
 if err=json.Unmarshal(data,&s.priorityRestore);err!=nil{return fmt.Errorf("解析优先级恢复记录失败: %w",err)}
 if s.priorityRestore==nil{s.priorityRestore=map[uint32]priorityRestoreRecord{}}
 // 启动时只载入恢复记录，不自动触发 UAC；用户执行需要管理员权限的操作后复用同一 Helper。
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

// SetMinimizeToTrayChanged registers the desktop window behavior callback.
func (s *Service) SetMinimizeToTrayChanged(callback func(bool)) { s.mu.Lock(); s.minimizeToTrayChanged = callback; s.mu.Unlock() }
