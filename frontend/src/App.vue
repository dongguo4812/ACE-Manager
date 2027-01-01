<script setup lang="ts">
import {computed,onMounted,onUnmounted,ref,watch} from "vue";
import {Events} from "@wailsio/runtime";
import {Service} from "../bindings/github.com/dongguo4812/ACE-Manager/internal/app";
type PageKey="overview"|"instances"|"monitor"|"optimizer"|"guard"|"settings";
type ACEInstance={path:string;version:string;sha256:string;signature:string;signatureStatus:string;signer:string;signatureDetail:string;change?:string;previousSha256?:string;manuallyVerified:boolean;verifiedAt?:string};
type ScanStatus={id:string;state:string;currentPath:string;scannedDirectories:number;foundCandidates:number;instances:ACEInstance[];issues:{path:string;error:string;category:string}[];error:string};
type ProcessEvent={type:string;processName:string;processId:number;parentProcessId:number;parentProcessName:string;parentExecutablePath:string;executablePath:string;timestamp:string;detail?:string};
type MonitorStatus={state:string;startedAt:string;sequence:number;events:ProcessEvent[];activeProcesses:ProcessEvent[];error:string};
type MonitorUpdate={sequence:number;event?:ProcessEvent;state?:string;error?:string};
type ACEProcessPriority={processName:string;processId:number;priorityClass:number;priorityManaged:boolean;error:string};
type UpdateInfo={currentVersion:string;hasRelease:boolean;latestVersion:string;releaseName:string;releaseNotes:string;releaseUrl:string;publishedAt:string;updateAvailable:boolean;currentNewer:boolean;packageType:string;assetName:string;assetSize:number};
type UpdateProgress={stage:string;percentage:number;downloaded:number;total:number;speed:number};
type GuardProcess={pid:number;parentPid:number;name:string;path:string;creationTime:number;depth?:number};
type GuardRule={name:string;path:string;parentName?:string;parentPath?:string;addedAt:string};
type GuardRecord={timestamp:string;name:string;pid:number;parentPid:number;parentName:string;path:string;result:string;detail?:string};
type GuardStatus={enabled:boolean;watching:boolean;rules:GuardRule[];history:GuardRecord[];error?:string};
const guardProcesses=ref<GuardProcess[]>([]),selectedGuardPids=ref<number[]>([]),collapsedGuardPids=ref<number[]>([]),guardStatus=ref<GuardStatus>({enabled:false,watching:false,rules:[],history:[]}),guardScanning=ref(false),guardBusy=ref(false),guardError=ref(""),guardMessage=ref("");
const guardChildPids=computed(()=>new Set(guardProcesses.value.map(p=>p.parentPid))),visibleGuardProcesses=computed(()=>{const collapsed=new Set(collapsedGuardPids.value),visible:GuardProcess[]=[];let hiddenDepth=-1;for(const p of guardProcesses.value){const depth=p.depth||0;if(hiddenDepth>=0){if(depth>hiddenDepth)continue;hiddenDepth=-1}visible.push(p);if(collapsed.has(p.pid))hiddenDepth=depth}return visible});
const activePage=ref<PageKey>("overview"),retentionDays=ref(30),logDirectory=ref(""),autoStartMonitor=ref(false),launchAtLogin=ref(false),minimizeToTray=ref(false),generalSettingsLoaded=ref(false),saving=ref(false),settingsMessage=ref(""),settingsError=ref(false),customRoot=ref(""),scanRoots=ref<string[]>([]),scanStatus=ref<ScanStatus|null>(null),scanError=ref("");
const priorityMeasurements=ref<ACEProcessPriority[]>([]),priorityError=ref(""),priorityLoading=ref(false),priorityBusyPid=ref(0),priorityMessage=ref("");
const currentAppVersion=ref(""),updateInfo=ref<UpdateInfo|null>(null),updateChecking=ref(false),updateInstalling=ref(false),updateCancelling=ref(false),updateError=ref(""),updateCheckedAt=ref(""),updateProgress=ref<UpdateProgress>({stage:"idle",percentage:0,downloaded:0,total:0,speed:0});let updatePollHandle:ReturnType<typeof setInterval>|undefined;const scanning=computed(()=>scanStatus.value?.state==="running");const monitorStatus=ref<MonitorStatus>({state:"stopped",startedAt:"",sequence:0,events:[],activeProcesses:[],error:""});let pollHandle:ReturnType<typeof setInterval>|undefined;let guardEventUnsubscribe:(()=>void)|undefined;let monitorLastSequence=0;let monitorSnapshotLoading=false;let monitorNeedsResync=false;let monitorRefreshInFlight:Promise<void>|null=null;let pendingMonitorUpdates:MonitorUpdate[]=[];let monitorEventUnsubscribe:(()=>void)|undefined;
const pageTitle=computed(()=>({overview:"运行概览",instances:"ACE 实例",monitor:"进程监控",optimizer:"进程优化",guard:"进程启动限制",settings:"设置"}[activePage.value]));
const monitorButtonLabel=computed(()=>monitorStatus.value.state==="running"?"停止监控":"启动监控");
const monitorButtonDisabled=computed(()=>monitorStatus.value.state==="starting"||monitorStatus.value.state==="stopping");
const navItems:{key:PageKey;label:string;icon:string;hint?:string}[]=[{key:"overview",label:"概览",icon:"◫"},{key:"instances",label:"ACE 实例",icon:"▣"},{key:"monitor",label:"进程监控",icon:"⌁"},{key:"optimizer",label:"进程优化",icon:"◈"},{key:"guard",label:"进程启动限制",icon:"⊘"},{key:"settings",label:"设置",icon:"⚙"}];
onMounted(async()=>{
 monitorEventUnsubscribe=Events.On("process-monitor:update",(message:any)=>handleMonitorUpdate(message.data as MonitorUpdate));
 guardEventUnsubscribe=Events.On("process-guard:update",(message:any)=>{guardStatus.value=message.data as GuardStatus});
 try{currentAppVersion.value=await Service.GetAppVersion();const s=await Service.GetLogSettings();retentionDays.value=s.retentionDays;logDirectory.value=s.logDirectory;autoStartMonitor.value=s.autoStartMonitor;launchAtLogin.value=s.launchAtLogin;minimizeToTray.value=s.minimizeToTray;generalSettingsLoaded.value=true;if(autoStartMonitor.value)await startMonitor();await refreshGuardStatus()}catch(e){generalSettingsLoaded.value=true;console.error("加载应用设置失败",e)}
});
onUnmounted(()=>{monitorEventUnsubscribe?.();if(pollHandle)clearInterval(pollHandle);guardEventUnsubscribe?.();if(updatePollHandle)clearInterval(updatePollHandle)});
watch(activePage,page=>{
 if(page==="optimizer"&&monitorStatus.value.state==="running")void refreshPriorities();
 if(page==="instances"||page==="monitor"||page==="optimizer")void refreshMonitor();
 if(page==="guard")void refreshGuardStatus();
});
function addScanRoot(){const v=customRoot.value.trim();if(v&&!scanRoots.value.some(x=>x.toLowerCase()===v.toLowerCase()))scanRoots.value.push(v);customRoot.value=""}
function removeScanRoot(v:string){scanRoots.value=scanRoots.value.filter(x=>x!==v)}
async function startScan(){if(scanning.value)return;scanError.value="";scanStatus.value=null;try{const id=await Service.StartACEScan(scanRoots.value);await refreshScan(id);if(pollHandle)clearInterval(pollHandle);pollHandle=setInterval(()=>void refreshScan(id),500)}catch(e){scanError.value=String(e)}}
async function refreshScan(id:string){try{const s=await Service.GetACEScanStatus(id);scanStatus.value=s;if(s.state!=="running"&&pollHandle){clearInterval(pollHandle);pollHandle=undefined}}catch(e){scanError.value=String(e);if(pollHandle)clearInterval(pollHandle);pollHandle=undefined}}
async function cancelScan(){if(scanStatus.value&&scanning.value){try{await Service.CancelACEScan(scanStatus.value.id)}catch(e){scanError.value=String(e)}}}
function syncMonitorDerivedState(){
 if(monitorStatus.value.state!=="running"){priorityMeasurements.value=[];return}
 const active=monitorStatus.value.activeProcesses||[];
 priorityMeasurements.value=priorityMeasurements.value.filter(item=>active.some(p=>p.processId===item.processId&&p.processName.toLowerCase()===item.processName.toLowerCase()));
 const hasUnloadedACE=active.some(p=>(p.processName.toLowerCase()==="sguard64.exe"||p.processName.toLowerCase()==="sguardsvc64.exe")&&!priorityMeasurements.value.some(item=>item.processId===p.processId));
 if(activePage.value==="optimizer"&&hasUnloadedACE&&!priorityLoading.value&&!priorityError.value)void refreshPriorities();
}
function applyMonitorUpdate(update:MonitorUpdate){
 if(update.state){monitorStatus.value.state=update.state;monitorStatus.value.error=update.error||""}
 if(!update.event){syncMonitorDerivedState();return}
 if(update.sequence<=monitorLastSequence)return;
 if(update.sequence!==monitorLastSequence+1){
  if(monitorSnapshotLoading)monitorNeedsResync=true;
  else void refreshMonitor();
  return;
 }
 monitorLastSequence=update.sequence;
 monitorStatus.value.sequence=update.sequence;
 monitorStatus.value.events=[...(monitorStatus.value.events||[]),update.event].slice(-200);
 const event=update.event;
 if(event.type==="start"||event.type==="snapshot"){
  const index=monitorStatus.value.activeProcesses.findIndex(p=>p.processId===event.processId);
  if(index>=0)monitorStatus.value.activeProcesses[index]=event;
  else monitorStatus.value.activeProcesses=[...monitorStatus.value.activeProcesses,event];
 }else if(event.type==="stop"){
  monitorStatus.value.activeProcesses=monitorStatus.value.activeProcesses.filter(p=>!(p.processId===event.processId&&p.processName.toLowerCase()===event.processName.toLowerCase()));
 }
 syncMonitorDerivedState();
}
function handleMonitorUpdate(update:MonitorUpdate){
 if(!update)return;
 if(monitorSnapshotLoading){pendingMonitorUpdates.push(update);return}
 applyMonitorUpdate(update);
}
function refreshMonitor():Promise<void>{
 if(monitorRefreshInFlight)return monitorRefreshInFlight;
 monitorSnapshotLoading=true;
 monitorRefreshInFlight=(async()=>{
  try{
   const snapshot=await Service.GetProcessMonitorStatus();
   monitorStatus.value=snapshot;
   monitorLastSequence=snapshot.sequence||0;
   const pending=pendingMonitorUpdates.sort((a,b)=>a.sequence-b.sequence);
   pendingMonitorUpdates=[];
   for(const update of pending)applyMonitorUpdate(update);
   syncMonitorDerivedState();
  }catch(e){monitorStatus.value.error=String(e)}
  finally{
   monitorSnapshotLoading=false;
   monitorRefreshInFlight=null;
   if(monitorNeedsResync){monitorNeedsResync=false;void refreshMonitor()}
  }
 })();
 return monitorRefreshInFlight;
}
async function startMonitor(){try{await Service.StartProcessMonitor();await refreshMonitor();if(activePage.value==="optimizer")await refreshPriorities()}catch(e){monitorStatus.value.error=String(e);await refreshMonitor()}}
async function stopMonitor(){try{await Service.StopProcessMonitor();await refreshMonitor()}catch(e){monitorStatus.value.error=String(e)}}
async function toggleMonitor(){if(monitorButtonDisabled.value)return;if(monitorStatus.value.state==="running"){await stopMonitor()}else{await startMonitor()}}
function processEventTime(value:string){try{return new Date(value).toLocaleString()}catch{return value}}
function observedProcessState(names:string[]){
 if(monitorStatus.value.state!=="running")return "未监控";
 const found=monitorStatus.value.activeProcesses?.some(p=>names.includes(p.processName));
 return found?"已观察到":"未观察到";
}
async function applyPriority(pid:number){
 priorityBusyPid.value=pid;priorityMessage.value="";
 try{await Service.ApplyACEProcessPriority(pid);priorityMessage.value="已调整为低（IDLE）优先级；原值已保存，可随时恢复。";await refreshPriorities()}
 catch(e){priorityMessage.value="调整失败："+String(e)}
 finally{priorityBusyPid.value=0}
}
async function restorePriority(pid:number){
 priorityBusyPid.value=pid;priorityMessage.value="";
 try{await Service.RestoreACEProcessPriority(pid);priorityMessage.value="已执行优先级恢复检查。";await refreshPriorities()}
 catch(e){priorityMessage.value="恢复失败："+String(e)}
 finally{priorityBusyPid.value=0}
}
function priorityClassLabel(value:number){
 const labels:Record<number,string>={64:"低（IDLE）",32:"正常",128:"高",256:"实时",32768:"高于正常",16384:"低于正常"};
 return labels[value]||"未知（"+value+"）";
}
function priorityFor(pid:number){return priorityMeasurements.value.find(x=>x.processId===pid)}
function currentPriorityLabel(pid:number){
 const item=priorityFor(pid);
 if(!item)return priorityLoading.value?"正在读取…":"尚未读取";
 if(item.error)return "读取失败："+item.error;
 if(!item.priorityClass)return "尚未取得优先级";
 return priorityClassLabel(item.priorityClass);
}
async function refreshPriorities(){
 if(monitorStatus.value.state!=="running"){priorityMeasurements.value=[];return}
 priorityLoading.value=true;priorityError.value="";
 try{priorityMeasurements.value=await Service.GetACEProcessPriorities()}
 catch(e){priorityError.value=String(e);priorityMeasurements.value=[]}
 finally{priorityLoading.value=false}
}
async function refreshGuardStatus(){try{guardStatus.value=await Service.GetProcessGuardStatus()}catch(e){guardError.value=String(e)}}
async function scanGuardProcesses(){guardScanning.value=true;guardError.value="";guardMessage.value="";selectedGuardPids.value=[];collapsedGuardPids.value=[];try{guardProcesses.value=arrangeGuardTree(await Service.ScanGuardProcesses());guardMessage.value="扫描完成，共发现 "+guardProcesses.value.length+" 个进程。"}catch(e){guardError.value=String(e)}finally{guardScanning.value=false}}
function arrangeGuardTree(items:GuardProcess[]){const byParent=new Map<number,GuardProcess[]>();const byPid=new Map(items.map(p=>[p.pid,p]));for(const p of items){const list=byParent.get(p.parentPid)||[];list.push(p);byParent.set(p.parentPid,list)}for(const list of byParent.values())list.sort((a,b)=>a.name.localeCompare(b.name));const out:GuardProcess[]=[];const seen=new Set<number>();const visit=(p:GuardProcess,depth:number)=>{if(seen.has(p.pid))return;seen.add(p.pid);out.push({...p,depth});for(const child of byParent.get(p.pid)||[])visit(child,depth+1)};const roots=items.filter(p=>!byPid.has(p.parentPid));roots.sort((a,b)=>a.name.localeCompare(b.name));for(const p of roots)visit(p,0);for(const p of items)visit(p,0);return out}
function guardHasChildren(pid:number){return guardChildPids.value.has(pid)}
function toggleGuardGroup(pid:number){collapsedGuardPids.value=collapsedGuardPids.value.includes(pid)?collapsedGuardPids.value.filter(x=>x!==pid):[...collapsedGuardPids.value,pid]}
function isGuardProtected(name:string){return ["sguard64.exe","sguardsvc64.exe","leagueclient.exe","leagueclientux.exe","league of legends.exe","riotclientservices.exe","riotclientux.exe","tfttencentclient.exe","tfttencentclient-win64-shipping.exe"].includes(name.toLowerCase())}
function toggleGuardSelection(pid:number){selectedGuardPids.value=selectedGuardPids.value.includes(pid)?selectedGuardPids.value.filter(x=>x!==pid):[...selectedGuardPids.value,pid]}
async function addGuardRules(){if(!selectedGuardPids.value.length)return;guardBusy.value=true;guardError.value="";try{await Service.AddProcessGuardRules(guardProcesses.value.filter(p=>selectedGuardPids.value.includes(p.pid)).map(({depth,...p})=>p));selectedGuardPids.value=[];guardMessage.value="已加入拦截列表；启用监控后会按规则检查进程。"}catch(e){guardError.value=String(e)}finally{guardBusy.value=false}}
async function removeGuardRule(path:string){guardBusy.value=true;guardError.value="";try{await Service.RemoveProcessGuardRule(path)}catch(e){guardError.value=String(e)}finally{guardBusy.value=false}}
async function setGuardEnabled(enabled:boolean){guardBusy.value=true;guardError.value="";try{await Service.SetProcessGuardEnabled(enabled)}catch(e){guardError.value=String(e)}finally{guardBusy.value=false}}
async function checkForUpdates(){
 updateChecking.value=true;updateError.value="";updateInfo.value=null;
 try{const result=await Service.CheckForUpdates();updateInfo.value=result;currentAppVersion.value=result.currentVersion;updateCheckedAt.value=new Date().toLocaleString()}
 catch(e){updateError.value=String(e)}
 finally{updateChecking.value=false}
}
function updateStageLabel(stage:string){
 return ({preparing:"准备更新",downloading:"正在下载",verifying:"正在校验文件",ready:"校验完成",launching:"正在启动更新程序",cancelled:"更新已取消",idle:"等待更新"} as Record<string,string>)[stage]||stage;
}
function formatBytes(value:number){
 if(value<1024)return value+" B";
 if(value<1024*1024)return (value/1024).toFixed(1)+" KB";
 return (value/1024/1024).toFixed(1)+" MB";
}
function formatDownloadSpeed(value:number){return formatBytes(value)+"/s"}
function updateRemainingLabel(){const remaining=Math.max(0,updateProgress.value.total-updateProgress.value.downloaded),speed=updateProgress.value.speed;if(speed<=0)return "正在计算剩余时间…";const seconds=Math.ceil(remaining/speed);if(seconds<60)return "预计剩余 "+seconds+" 秒";const minutes=Math.ceil(seconds/60);return "预计剩余 "+minutes+" 分钟"}
async function refreshUpdateProgress(){
 try{updateProgress.value=await Service.GetUpdateProgress()}catch(e){console.error("读取更新进度失败",e)}
}
async function cancelUpdate(){
 if(!updateInstalling.value||updateCancelling.value)return;
 updateCancelling.value=true;
 try{await Service.CancelUpdate()}catch(e){updateError.value=String(e);updateCancelling.value=false}
}
async function installUpdate(){
 if(updateInstalling.value||!updateInfo.value?.updateAvailable)return;
 updateInstalling.value=true;updateError.value="";updateProgress.value={stage:"preparing",percentage:0,downloaded:0,total:updateInfo.value.assetSize||0,speed:0};
 await refreshUpdateProgress();
 if(updatePollHandle)clearInterval(updatePollHandle);
 updatePollHandle=setInterval(()=>void refreshUpdateProgress(),300);
 try{await Service.InstallUpdate()}
 catch(e){updateError.value=updateCancelling.value?"更新已取消":String(e);updateInstalling.value=false;updateCancelling.value=false;if(updatePollHandle){clearInterval(updatePollHandle);updatePollHandle=undefined}}
}
async function saveGeneralSettings(){saving.value=true;settingsMessage.value="";try{await Service.SetMonitorAutoStart(autoStartMonitor.value);await Service.SetLaunchAtLogin(launchAtLogin.value);await Service.SetMinimizeToTray(minimizeToTray.value);settingsMessage.value="常规设置已保存";settingsError.value=false}catch(e){settingsMessage.value="保存失败："+String(e);settingsError.value=true}finally{saving.value=false}}
watch([autoStartMonitor,launchAtLogin,minimizeToTray],()=>{if(generalSettingsLoaded.value)void saveGeneralSettings()});
async function saveLogSettings(){saving.value=true;settingsMessage.value="";try{await Service.SetLogRetentionDays(retentionDays.value);settingsMessage.value="日志设置已保存";settingsError.value=false}catch(e){settingsMessage.value="保存失败："+String(e);settingsError.value=true}finally{saving.value=false}}
function signatureLabel(item:ACEInstance){
 const labels:Record<string,string>={valid:"签名有效",invalid:"签名无效",unsigned:"未签名",unable_to_verify:"无法验证"};
 const label=labels[item.signatureStatus]||"无法验证";
 return [label,item.signer||"未提供签名者",item.signatureDetail||""].filter(Boolean).join(" · ");
}
function changeLabel(change?:string){return ({new:"新发现",unchanged:"未变化",modified:"文件内容已变化"} as Record<string,string>)[change||""]||"未比较"}
function instanceRunningState(item:ACEInstance){
 if(monitorStatus.value.state!=="running")return "未监控";
 const normalize=(value:string)=>value.replaceAll("\\","/").toLowerCase();
 return monitorStatus.value.activeProcesses?.some(p=>p.processName.toLowerCase()==="sguard64.exe"&&p.executablePath&&normalize(p.executablePath)===normalize(item.path))?"当前运行":"未观察到运行";
}
async function toggleManualVerification(item:ACEInstance){
 try{
  const next=!item.manuallyVerified;
  await Service.SetACEInstanceVerification(item.path,next);
  item.manuallyVerified=next;
  item.verifiedAt=next?new Date().toISOString():"";
 }catch(e){scanError.value="更新人工核验状态失败："+String(e)}
}

async function copyPath(path:string){try{await navigator.clipboard.writeText(path)}catch{scanError.value="复制失败，请手动选择文件路径"}}
</script>
<template>
<div class="app-shell"><aside class="sidebar"><div class="brand"><div class="brand-mark">ACE</div><div><div class="brand-name">ACE Manager</div><div class="brand-subtitle">反作弊实例管理工具</div></div></div><div class="nav-caption">工作区</div><nav class="navigation"><button v-for="item in navItems" :key="item.key" class="nav-item" :class="{active:activePage===item.key}" @click="activePage=item.key"><span class="nav-icon">{{item.icon}}</span><span class="nav-label">{{item.label}}</span><span v-if="item.hint" class="nav-hint">{{item.hint}}</span></button></nav><div class="sidebar-bottom"><div class="connection-indicator"><span></span>本地运行</div><div class="version-label">ACE Manager · {{currentAppVersion? "v"+currentAppVersion : "…" }}</div></div></aside>
<main class="main-area"><header class="topbar"><div><div class="eyebrow">ACE MANAGER / WORKSPACE</div><h1>{{pageTitle}}</h1></div><div class="topbar-status"><span class="status-dot"></span>{{activePage==='guard'?'进程启动限制':'本地只读扫描'}}</div></header>
<section v-if="activePage==='overview'" class="content"><div class="welcome-panel"><div><div class="welcome-kicker">PROJECT STATUS</div><h2>ACE 实例管理与进程监控</h2><p>支持 ACE 实例扫描与人工核验、Riot/League/ACE 进程监控，以及按需调整已核验 SGuard64.exe 的进程优先级。扫描和监控不会自动终止或修改 ACE 文件、服务与驱动。</p></div><div class="welcome-symbol">ACE</div></div><div class="section-heading"><div><h2>功能模块</h2><p>查看当前已实现的功能模块。</p></div></div><div class="module-grid"><article class="module-card"><div class="module-icon blue">▣</div><div class="module-meta"><span class="state-tag current">已完成</span></div><h3>ACE 实例管理</h3><p>支持默认目录与自定义目录扫描，展示候选文件的哈希和签名证据。</p><button class="text-action" @click="activePage='instances'">打开实例管理 →</button></article><article class="module-card"><div class="module-icon violet">⌁</div><div class="module-meta"><span class="state-tag current">已完成</span></div><h3>进程监控</h3><p>实时观察 Riot、League 与 ACE 相关进程的启动、退出和当前运行状态。</p><button class="text-action" @click="activePage='monitor'">查看模块 →</button></article><article class="module-card"><div class="module-icon amber">◈</div><div class="module-meta"><span class="state-tag current">可选功能</span></div><h3>进程优化</h3><p>支持对已人工核验的 SGuard64.exe 手动设置低（IDLE）优先级，并可恢复原优先级及持久化设置。</p><button class="text-action" @click="activePage='optimizer'">查看模块 →</button></article></div><div class="notice-panel"><div class="notice-icon">i</div><div><strong>安全边界</strong><p>扫描只读取文件内容和元数据，不会自动启动、终止、替换或修改 ACE 服务和驱动，也不会绕过反作弊校验。</p></div></div></section>
<section v-else-if="activePage==='instances'" class="content instances-content"><div class="section-heading instance-heading"><div><h2>ACE 实例发现</h2><p>查找 SGuard64.exe 候选文件，并展示可核查的本地证据。</p></div><button class="primary-button" :disabled="scanning" @click="startScan">{{scanning?"扫描中…":"开始扫描"}}</button></div>
<article class="settings-card scan-config"><div class="setting-row"><div class="setting-copy"><h3>扫描范围</h3><p>未添加自定义目录时，Windows 将检查常见游戏和程序目录。</p></div><span class="scan-scope">{{scanRoots.length?scanRoots.length+" 个自定义目录":"使用默认目录"}}</span></div><div class="root-entry"><input v-model="customRoot" placeholder="输入目录，例如 D:\Games" @keydown.enter="addScanRoot"><button class="secondary-button" @click="addScanRoot">添加目录</button></div><div v-if="scanRoots.length" class="root-list"><div v-for="root in scanRoots" :key="root" class="root-chip"><span>{{root}}</span><button aria-label="移除目录" @click="removeScanRoot(root)">×</button></div></div></article>
<div v-if="scanError" class="error-panel">{{scanError}}</div><article v-if="scanStatus" class="scan-progress-card"><div class="progress-top"><strong>{{scanning?"正在扫描":scanStatus.state==="completed"?"扫描完成":scanStatus.state==="cancelled"?"扫描已取消":"扫描失败"}}</strong><span>{{scanStatus.scannedDirectories}} 个目录 · {{scanStatus.foundCandidates}} 个候选文件</span></div><div class="progress-track"><div v-if="scanning" class="progress-indeterminate"></div><div v-else class="progress-complete"></div></div><div class="current-path">{{scanStatus.currentPath||"正在准备扫描…"}}</div><button v-if="scanning" class="cancel-button" @click="cancelScan">取消扫描</button><div v-if="scanStatus.error" class="error-panel">{{scanStatus.error}}</div></article>
<div v-if="scanStatus?.instances.length" class="instance-list"><article v-for="item in scanStatus.instances" :key="item.path" class="instance-card"><div class="instance-card-head"><div><span class="state-tag current">PE 文件头有效</span><span class="state-tag">{{changeLabel(item.change)}}</span><h3>SGuard64.exe</h3></div><div class="instance-actions"><button class="copy-button" @click="toggleManualVerification(item)">{{item.manuallyVerified?"取消人工核验":"标记为已人工核验"}}</button><button class="copy-button" @click="copyPath(item.path)">复制路径</button></div></div><div class="evidence-row"><span>核验状态</span><code>{{item.manuallyVerified?"已人工核验（用户确认）":"候选实例，尚未人工核验"}}</code></div><div class="evidence-row"><span>运行状态</span><code>{{instanceRunningState(item)}}</code></div><div class="evidence-row"><span>文件路径</span><code>{{item.path}}</code></div><div class="evidence-row"><span>文件版本</span><code>{{item.version||"未知"}}</code></div><div class="evidence-row"><span>SHA-256</span><code class="hash-value">{{item.sha256}}</code></div><div class="evidence-row"><span>Authenticode</span><code>{{signatureLabel(item)}}</code></div><div v-if="item.previousSha256" class="evidence-row"><span>上次 SHA-256</span><code class="hash-value">{{item.previousSha256}}</code></div><p class="evidence-note">人工核验仅记录用户对该路径的检查，不代表官方认证；运行状态仅依据当前监控观察到的进程路径。</p></article></div><div v-else-if="scanStatus&&!scanning&&scanStatus.state==='completed'" class="empty-state">扫描完成，未发现通过 PE 文件头检查的 SGuard64.exe 候选文件。</div><div v-if="scanStatus?.issues.length" class="issues-panel"><h3>扫描提示与错误（{{scanStatus.issues.length}}）</h3><div v-for="(issue,index) in scanStatus.issues" :key="index" class="issue-row"><code>{{issue.path}} · {{issue.category}}</code><span>{{issue.error}}</span></div></div><div v-if="!scanStatus" class="empty-state">尚未开始扫描。可直接扫描默认目录，也可以添加一个或多个自定义目录。</div></section>


<section v-else-if="activePage==='settings'" class="content settings-content">
<div class="section-heading"><div><h2>常规设置</h2><p>管理程序启动方式、窗口行为与进程监控。</p></div></div>
<article class="settings-card">
<div class="setting-row"><div class="setting-copy"><h3>开机时启动 ACE Manager</h3><p>当前 Windows 用户登录后自动启动 ACE Manager，无需管理员权限。</p></div><label class="setting-toggle"><input type="checkbox" v-model="launchAtLogin"><span>{{launchAtLogin?"已开启":"已关闭"}}</span></label></div>
<div class="setting-divider"></div>
<div class="setting-row"><div class="setting-copy"><h3>自动开启进程监控</h3><p>应用启动后自动启动 WMI 进程监控；如需管理员辅助进程，会按需显示 UAC 授权提示。</p></div><label class="setting-toggle"><input type="checkbox" v-model="autoStartMonitor"><span>{{autoStartMonitor?"已开启":"已关闭"}}</span></label></div>
<div class="setting-divider"></div>
<div class="setting-row"><div class="setting-copy"><h3>最小化到系统托盘</h3><p>点击窗口最小化按钮后隐藏到系统托盘；点击托盘图标可恢复窗口。</p></div><label class="setting-toggle"><input type="checkbox" v-model="minimizeToTray"><span>{{minimizeToTray?"已开启":"已关闭"}}</span></label></div>
<div class="settings-actions"><span class="save-message" :class="{error:settingsError}">{{settingsMessage}}</span><button class="primary-button" :disabled="saving" @click="saveGeneralSettings">{{saving?"保存中…":"保存常规设置"}}</button></div>
</article>
<div class="section-heading"><div><h2>版本更新</h2><p>在应用内检查、下载并安装正式版本，无需手动打开下载页面。</p></div></div>
<article class="settings-card">
<div class="setting-row"><div class="setting-copy"><h3>当前版本</h3><p>v{{currentAppVersion||"读取中…"}}</p></div><button class="secondary-button" :disabled="updateChecking||updateInstalling" @click="checkForUpdates">{{updateChecking?"正在检查…":"检查更新"}}</button></div>
<div v-if="updateCheckedAt" class="evidence-note">上次检查：{{updateCheckedAt}}</div>
<div v-if="updateError" class="error-panel">{{updateError}}</div>
<div v-if="updateInfo&&!updateInfo.hasRelease" class="empty-state">GitHub 尚未发布正式版本。</div>
<div v-else-if="updateInfo&&updateInfo.updateAvailable" class="update-result">
<strong>发现新版本：{{updateInfo.latestVersion}}</strong>
<p>{{updateInfo.releaseName}} · 当前版本 v{{updateInfo.currentVersion}}</p>
<div v-if="updateInfo.publishedAt" class="evidence-note">发布时间：{{new Date(updateInfo.publishedAt).toLocaleString()}}</div>
<div class="evidence-note">更新包：{{updateInfo.packageType==="installer"?"安装版":"便携版"}} · {{updateInfo.assetName}} · {{formatBytes(updateInfo.assetSize)}}</div>
<div v-if="updateInfo.releaseNotes" class="update-notes">{{updateInfo.releaseNotes}}</div>
<button class="primary-button" :disabled="updateInstalling" @click="installUpdate">{{updateInstalling?"正在更新…":"立即更新"}}</button>
<div v-if="updateInstalling" class="update-progress">
<div class="progress-top"><strong>{{updateStageLabel(updateProgress.stage)}}</strong><span>{{updateProgress.total?formatBytes(updateProgress.downloaded)+" / "+formatBytes(updateProgress.total):"请稍候…"}}</span></div>
<div class="progress-track"><div class="progress-complete" :style="{width:Math.min(100,Math.max(0,updateProgress.percentage))+'%'}"></div></div>
<div class="evidence-note">{{Math.round(updateProgress.percentage)}}% · {{updateProgress.stage==="downloading"?formatDownloadSpeed(updateProgress.speed)+" · "+updateRemainingLabel():"下载完成后会自动校验、替换程序并重新启动。"}}</div><button class="cancel-button" :disabled="updateCancelling||updateProgress.stage==='launching'||updateProgress.stage==='ready'" @click="cancelUpdate">{{updateCancelling?"正在取消…":"取消更新"}}</button>
</div>
</div>
<div v-else-if="updateInfo&&updateInfo.hasRelease" class="save-message">{{updateInfo.currentNewer?"当前版本高于 GitHub 最新正式版本":"当前已是最新正式版本"}}（{{updateInfo.latestVersion}}）。</div>
</article>
<div class="section-heading"><div><h2>日志管理</h2><p>日志文件与保留策略。</p></div></div>
<article class="settings-card">
<div class="setting-row"><div class="setting-copy"><h3>日志保留天数</h3><p>超出保留期限的历史日志会在应用启动及更新保留设置时自动清理。</p></div><select v-model.number="retentionDays" class="retention-select"><option :value="7">7 天</option><option :value="15">15 天</option><option :value="30">30 天</option><option :value="60">60 天</option><option :value="90">90 天</option><option :value="180">180 天</option><option :value="365">365 天</option><option :value="0">永久保留</option></select></div>
<div class="setting-divider"></div>
<div class="setting-row"><div class="setting-copy"><h3>日志文件位置</h3><p>所有模块共用一个按日期命名的日志文件。</p></div><code class="path-value">{{logDirectory||"读取中…"}}</code></div>
<div class="setting-divider"></div>
<div class="setting-row"><div class="setting-copy"><h3>日志命名规则</h3><p>每天自动创建一个新文件。</p></div><code class="path-value">ACE-Manager-YYYY-MM-DD.log</code></div>
<div class="settings-actions"><span class="save-message" :class="{error:settingsError}">{{settingsMessage}}</span><button class="primary-button" :disabled="saving" @click="saveLogSettings">{{saving?"保存中…":"保存日志设置"}}</button></div>
</article></section>
<section v-else-if="activePage==='monitor'" class="content monitor-content"><div class="section-heading instance-heading"><div><h2>进程生命周期监控</h2><p>通过临时 WMI 事件订阅观察 Riot、League 与 ACE 相关进程，不创建永久订阅。</p></div><div class="monitor-actions"><button class="primary-button" :disabled="monitorButtonDisabled" @click="toggleMonitor">{{monitorButtonLabel}}</button></div></div><article class="settings-card monitor-summary"><div class="setting-row"><div class="setting-copy"><h3>监听状态</h3><p>仅记录匹配的进程启动与退出事件；不启动或终止任何游戏或 ACE 进程。</p></div><span class="monitor-state" :class="monitorStatus.state">{{monitorStatus.state==='running'?'正在监听':monitorStatus.state==='starting'?'正在启动':monitorStatus.state==='stopping'?'正在停止':monitorStatus.state==='error'?'监听异常':'已停止'}}</span></div><div v-if="monitorStatus.startedAt" class="monitor-meta">启动时间：{{processEventTime(monitorStatus.startedAt)}} · 已记录 {{monitorStatus.events.length}} 条事件</div><div v-if="monitorStatus.error" class="error-panel">{{monitorStatus.error}}</div></article><article class="settings-card launch-evidence"><div class="launch-evidence-grid"><div><span>客户端活动</span><strong>{{observedProcessState(["RiotClientServices.exe","RiotClientUx.exe","LeagueClient.exe","LeagueClientUx.exe"])}}</strong></div><div><span>游戏主进程</span><strong>{{observedProcessState(["League of Legends.exe"])}}</strong></div><div><span>ACE 用户态进程</span><strong>{{observedProcessState(["SGuard64.exe"])}}</strong></div><div><span>ACE 服务相关进程</span><strong>{{observedProcessState(["SGuardSvc64.exe"])}}</strong></div><div><span>ACE 初始化状态</span><strong>未知</strong></div></div><p>这些状态仅表示监控观察到的进程证据。进程存在不能证明 ACE 驱动已加载或初始化成功。</p></article><div class="section-heading"><div><h2>当前观察到的进程</h2><p>启动时快照与本次监听捕获的启动事件合并；退出事件按 PID 和进程名移除。</p></div></div><div v-if="monitorStatus.activeProcesses?.length" class="event-list"><article v-for="(event,index) in monitorStatus.activeProcesses" :key="event.processId+'-'+event.processName+'-'+index" class="event-card"><div class="event-card-top"><span class="event-kind snapshot">当前存在</span><strong>{{event.processName}}</strong><time>PID {{event.processId}}</time></div><div class="event-details"><span>父 PID：{{event.parentProcessId}} {{event.parentProcessName||''}}</span><span>映像路径：{{event.executablePath||'无法读取'}}</span></div></article></div><div v-else class="empty-state">当前没有观察到目标进程。</div><div class="section-heading"><div><h2>事件历史</h2><p>仅显示最近 20 条事件，应用退出时自动停止监听。</p></div></div><div v-if="monitorStatus.events.length" class="event-list"><article v-for="(event,index) in [...monitorStatus.events].slice(-20).reverse()" :key="event.processId+'-'+event.timestamp+'-'+index" class="event-card"><div class="event-card-top"><span class="event-kind" :class="event.type">{{event.type==='start'?'进程启动':event.type==='stop'?'进程退出':event.type==='priority'?'优先级调整':'监控启动时已存在'}}</span><strong>{{event.processName}}</strong><time>{{processEventTime(event.timestamp)}}</time></div><div class="event-details"><template v-if="event.type==='priority'"><span>PID：{{event.processId}}</span><span>{{event.detail||'进程优先级已调整'}}</span></template><template v-else><span>PID：{{event.processId}}</span><span>父 PID：{{event.parentProcessId}} {{event.parentProcessName||''}}</span><span>父进程路径：{{event.parentExecutablePath||'无法读取'}}</span><span>映像路径：{{event.executablePath||'事件发生时无法读取'}}</span></template></div></article></div><div v-else class="empty-state">尚无进程事件。启动监控后，符合筛选条件的 Riot、League 和 ACE 进程事件会显示在这里。</div></section>

<section v-else-if="activePage==='guard'" class="content guard-content">
<div class="section-heading instance-heading"><div><h2>进程启动限制</h2><p>手动扫描、选择目标进程；启用监控后每秒检查规则涉及的进程。</p></div><label class="setting-toggle"><input type="checkbox" :checked="guardStatus.enabled" :disabled="guardBusy||guardStatus.rules.length===0" @change="setGuardEnabled(!guardStatus.enabled)"><span>{{guardStatus.enabled?'持续监控已开启':'持续监控已停止'}}</span></label></div>
<article class="settings-card guard-summary"><div class="setting-row"><div class="setting-copy"><h3>进程检查状态</h3><p>只检查拦截列表中的 EXE；发现后核对完整映像路径和进程身份，再尝试结束。</p></div><span class="monitor-state" :class="guardStatus.watching?'running':guardStatus.error?'error':''">{{guardStatus.watching?'正在监听':guardStatus.error?'监听异常':'已停止'}}</span></div><div v-if="guardStatus.error" class="error-panel">{{guardStatus.error}}</div></article>
<div class="section-heading"><div><h2>扫描当前进程</h2><p>扫描只读取进程信息，不会结束或修改任何进程。请手动勾选目标。</p></div><button class="primary-button" :disabled="guardScanning||guardBusy" @click="scanGuardProcesses">{{guardScanning?'扫描中…':'扫描进程'}}</button></div>
<div v-if="guardProcesses.length" class="settings-card guard-process-list"><div class="guard-list-head"><span>进程名称</span><span>PID · 完整路径</span></div><div v-for="p in visibleGuardProcesses" :key="p.pid" class="guard-process-row" :style="{paddingLeft:(12+(p.depth||0)*18)+'px'}"><button v-if="guardHasChildren(p.pid)" class="guard-group-toggle" type="button" :aria-label="collapsedGuardPids.includes(p.pid)?'展开进程组':'折叠进程组'" @click="toggleGuardGroup(p.pid)">{{collapsedGuardPids.includes(p.pid)?'▸':'▾'}}</button><span v-else class="guard-group-spacer"></span><input type="checkbox" :checked="selectedGuardPids.includes(p.pid)" :disabled="guardBusy||isGuardProtected(p.name)||!p.path||!p.creationTime" @change="toggleGuardSelection(p.pid)"><span class="guard-process-name"><strong>{{p.name}}</strong><small>PID {{p.pid}} · 父 PID {{p.parentPid}}</small></span><span class="guard-process-meta"><code>{{p.path||'无法读取完整路径'}}</code></span></div><div class="settings-actions"><span class="save-message">{{selectedGuardPids.length}} 个进程已选择</span><button class="primary-button" :disabled="guardBusy||selectedGuardPids.length===0" @click="addGuardRules">加入拦截列表</button></div></div><div v-else class="empty-state">尚未扫描进程。点击「扫描进程」后，手动选择需要自动结束的目标。</div>
<div class="section-heading"><div><h2>拦截列表（{{guardStatus.rules.length}}）</h2><p>删除规则会同步更新目标进程检查列表。</p></div></div>
<div v-if="guardStatus.rules.length" class="settings-card guard-rule-list"><article v-for="rule in guardStatus.rules" :key="rule.path" class="guard-rule-row"><div><strong>{{rule.name}}</strong><code>{{rule.path}}</code><small>父进程：{{rule.parentName||'未记录'}} · {{rule.parentPath||'未记录路径'}}</small></div><button class="copy-button" :disabled="guardBusy" @click="removeGuardRule(rule.path)">删除规则</button></article></div><div v-else class="empty-state">拦截列表为空。选中进程并加入后，目标才会被纳入检查。</div>
<div class="section-heading"><div><h2>最近拦截历史</h2><p>仅显示最近 20 条处理记录，包括结束失败原因。</p></div></div>
<div v-if="guardStatus.history.length" class="event-list"><article v-for="(record,index) in [...guardStatus.history].slice(-20).reverse()" :key="record.timestamp+'-'+record.pid+'-'+index" class="event-card"><div class="event-card-top"><span class="event-kind" :class="record.result==='已结束'?'start':'stop'">{{record.result}}</span><strong>{{record.name}}</strong><time>{{processEventTime(record.timestamp)}}</time></div><div class="event-details"><span>PID：{{record.pid}}</span><span>父 PID：{{record.parentPid}} {{record.parentName}}</span><span>{{record.path}}</span><span>{{record.detail}}</span></div></article></div><div v-else class="empty-state">尚无拦截记录。</div>
<div v-if="guardError" class="error-panel">{{guardError}}</div><div v-if="guardMessage" class="save-message">{{guardMessage}}</div>
<div class="notice-panel"><div class="notice-icon">i</div><div><strong>重要说明</strong><p>当前实现每秒查询一次进程列表，发现目标后再核对完整映像路径和进程身份并尝试结束；因此不能保证在进程执行代码前阻止启动。父进程信息仅作记录，不参与规则匹配。</p></div></div>
</section>
<section v-else-if="activePage==='optimizer'" class="content optimizer-content">
<div class="section-heading instance-heading"><div><h2>可选进程优先级调整</h2><p>仅对当前监控到且已人工核验、路径与哈希一致的 SGuard64.exe 开放；默认不修改任何进程。</p></div></div>
<article class="notice-panel"><div class="notice-icon">i</div><div><strong>手动调整，可恢复</strong><p>点击后按需请求管理员辅助进程授权，主界面始终保持普通权限。低（IDLE）优先级设置会按已人工核验的 ACE 文件路径持久保存；电脑或游戏重启后，监控再次发现该 SGuard64.exe 时会自动重新应用。点击“恢复原优先级”会恢复当前进程，并取消该路径的自动应用设置。不会修改 CPU 亲和性、磁盘 I/O 优先级、服务或驱动。</p></div></article>
<article class="settings-card priority-card">
<div v-if="monitorStatus.state!=='running'" class="empty-state">请先启动进程监控，再查看 ACE 进程优先级。</div>
<div v-else-if="monitorStatus.activeProcesses?.some(p=>p.processName.toLowerCase()==='sguard64.exe'||p.processName.toLowerCase()==='sguardsvc64.exe')" class="priority-process-list">
<div v-for="proc in monitorStatus.activeProcesses.filter(p=>p.processName.toLowerCase()==='sguard64.exe'||p.processName.toLowerCase()==='sguardsvc64.exe')" :key="proc.processId" class="priority-process">
<div><strong>{{proc.processName}} · PID {{proc.processId}}</strong><code>{{proc.executablePath||"无法读取映像路径"}}</code><span>当前优先级：{{currentPriorityLabel(proc.processId)}}</span><span v-if="priorityFor(proc.processId)?.priorityManaged" class="evidence-note">已由 ACE Manager 调整，可恢复原优先级</span><div v-if="priorityFor(proc.processId)?.error" class="error-panel">{{priorityFor(proc.processId)?.error}}</div><span v-if="proc.processName.toLowerCase()==='sguardsvc64.exe'" class="evidence-note">ACE 服务进程仅供观察，不开放优先级调整。</span></div>
<div class="priority-actions"><template v-if="proc.processName.toLowerCase()==='sguard64.exe'"><button class="secondary-button" :disabled="priorityLoading||priorityBusyPid!==0||!priorityFor(proc.processId)||!!priorityFor(proc.processId)?.error||(priorityFor(proc.processId)?.priorityClass===64&&!priorityFor(proc.processId)?.priorityManaged)" @click="priorityFor(proc.processId)?.priorityManaged?restorePriority(proc.processId):applyPriority(proc.processId)">{{priorityFor(proc.processId)?.priorityManaged?"恢复原优先级":"设为低优先级"}}</button></template><span v-else class="state-tag">只读</span></div>
</div></div>
<div v-else class="empty-state">尚未观察到 ACE 进程。</div>
<div v-if="priorityError" class="error-panel">{{priorityError}}</div>
<div v-if="priorityMessage" class="save-message">{{priorityMessage}}</div>
<div v-if="monitorStatus.state==='running'&&priorityLoading" class="evidence-note">正在读取 ACE 进程优先级…</div>
</article></section><section v-else class="content placeholder-content"><div class="placeholder-card"><div class="placeholder-symbol">◈</div><span class="state-tag planned">后续阶段</span><h2>{{pageTitle}}</h2><p>模块仍在开发中。</p><button class="secondary-button" @click="activePage='overview'">返回概览</button></div></section>
</main></div></template>