<script setup lang="ts">
import {computed,onMounted,onUnmounted,ref,watch} from "vue";
import {AppService} from "../bindings/github.com/dongguo4812/ACE-Manager";
type PageKey="overview"|"instances"|"monitor"|"optimizer"|"settings";
type ACEInstance={path:string;version:string;sha256:string;signature:string;signatureStatus:string;signer:string;signatureDetail:string;change?:string;previousSha256?:string;manuallyVerified:boolean;verifiedAt?:string};
type ScanStatus={id:string;state:string;currentPath:string;scannedDirectories:number;foundCandidates:number;instances:ACEInstance[];issues:{path:string;error:string;category:string}[];error:string};
type ProcessEvent={type:string;processName:string;processId:number;parentProcessId:number;parentProcessName:string;parentExecutablePath:string;executablePath:string;timestamp:string};
type MonitorStatus={state:string;startedAt:string;events:ProcessEvent[];activeProcesses:ProcessEvent[];error:string};
type PerformanceMeasurement={processName:string;processId:number;processIdentity:string;executablePath:string;elapsedMilliseconds:number;cpuPercent:number;readBytesPerSecond:number;writeBytesPerSecond:number;readOperationsPerSecond:number;writeOperationsPerSecond:number;affinityMask:number;systemAffinityMask:number;affinityAvailable:boolean;ioAvailable:boolean;ioError:string;priorityClass:number;priorityManaged:boolean;priorityError:string;measuredAt:string;error:string};
const activePage=ref<PageKey>("overview"),retentionDays=ref(30),logDirectory=ref(""),autoStartMonitor=ref(false),launchAtLogin=ref(false),minimizeToTray=ref(false),saving=ref(false),settingsMessage=ref(""),settingsError=ref(false),customRoot=ref(""),scanRoots=ref<string[]>([]),scanStatus=ref<ScanStatus|null>(null),scanError=ref("");
const performanceMeasurements=ref<PerformanceMeasurement[]>([]),performanceBaseline=ref<PerformanceMeasurement[]>([]),baselineCapturedAt=ref(""),performanceError=ref(""),performanceLoading=ref(false),priorityBusyPid=ref(0),priorityMessage=ref("");const scanning=computed(()=>scanStatus.value?.state==="running");const monitorStatus=ref<MonitorStatus>({state:"stopped",startedAt:"",events:[],activeProcesses:[],error:""});let pollHandle:ReturnType<typeof setInterval>|undefined;let monitorPollHandle:ReturnType<typeof setInterval>|undefined;
const pageTitle=computed(()=>({overview:"运行概览",instances:"ACE 实例",monitor:"进程监控",optimizer:"性能优化",settings:"设置"}[activePage.value]));
const monitorButtonLabel=computed(()=>monitorStatus.value.state==="running"?"停止监控":"启动监控");
const monitorButtonDisabled=computed(()=>monitorStatus.value.state==="starting"||monitorStatus.value.state==="stopping");
const navItems:{key:PageKey;label:string;icon:string;hint?:string}[]=[{key:"overview",label:"概览",icon:"◫"},{key:"instances",label:"ACE 实例",icon:"▣"},{key:"monitor",label:"进程监控",icon:"⌁",hint:"开发中"},{key:"optimizer",label:"性能优化",icon:"◈",hint:"开发中"},{key:"settings",label:"设置",icon:"⚙"}];
onMounted(async()=>{try{const s=await AppService.GetLogSettings();retentionDays.value=s.retentionDays;logDirectory.value=s.logDirectory;autoStartMonitor.value=s.autoStartMonitor;launchAtLogin.value=s.launchAtLogin;minimizeToTray.value=s.minimizeToTray;if(autoStartMonitor.value)await startMonitor()}catch(e){console.error("加载日志设置失败",e)}});
onUnmounted(()=>{if(pollHandle)clearInterval(pollHandle);if(monitorPollHandle)clearInterval(monitorPollHandle)});
watch(activePage,page=>{if(page==="optimizer"&&monitorStatus.value.state==="running")void measurePerformance()});
function addScanRoot(){const v=customRoot.value.trim();if(v&&!scanRoots.value.some(x=>x.toLowerCase()===v.toLowerCase()))scanRoots.value.push(v);customRoot.value=""}
function removeScanRoot(v:string){scanRoots.value=scanRoots.value.filter(x=>x!==v)}
async function startScan(){if(scanning.value)return;scanError.value="";scanStatus.value=null;try{const id=await AppService.StartACEScan(scanRoots.value);await refreshScan(id);if(pollHandle)clearInterval(pollHandle);pollHandle=setInterval(()=>void refreshScan(id),500)}catch(e){scanError.value=String(e)}}
async function refreshScan(id:string){try{const s=await AppService.GetACEScanStatus(id);scanStatus.value=s;if(s.state!=="running"&&pollHandle){clearInterval(pollHandle);pollHandle=undefined}}catch(e){scanError.value=String(e);if(pollHandle)clearInterval(pollHandle);pollHandle=undefined}}
async function cancelScan(){if(scanStatus.value&&scanning.value){try{await AppService.CancelACEScan(scanStatus.value.id)}catch(e){scanError.value=String(e)}}}
async function refreshMonitor(){
 try{
  monitorStatus.value=await AppService.GetProcessMonitorStatus();
  if(monitorStatus.value.state!=="running"){
   // 监控停止或异常后，不再把上次会话的采样/优先级显示为当前状态。
   performanceMeasurements.value=[];
  }else{
   const active=monitorStatus.value.activeProcesses||[];
   const normalize=(value:string)=>value.replaceAll("\\","/").toLowerCase();
   performanceMeasurements.value=performanceMeasurements.value.filter(item=>{
    const process=active.find(p=>p.processId===item.processId&&p.processName.toLowerCase()===item.processName.toLowerCase());
    if(!process)return false;
    if(process.executablePath&&item.executablePath&&normalize(process.executablePath)!==normalize(item.executablePath))return false;
    // 同 PID/名称重新启动时，较新的启动事件意味着旧采样已过期。
    if(process.timestamp&&item.measuredAt&&Date.parse(process.timestamp)>Date.parse(item.measuredAt))return false;
    return true;
   });
  }
  if((monitorStatus.value.state==="stopped"||monitorStatus.value.state==="error")&&monitorPollHandle){clearInterval(monitorPollHandle);monitorPollHandle=undefined}
 }catch(e){monitorStatus.value.error=String(e)}
}
async function startMonitor(){try{await AppService.StartProcessMonitor();await refreshMonitor();if(monitorPollHandle)clearInterval(monitorPollHandle);monitorPollHandle=setInterval(()=>void refreshMonitor(),500);if(activePage.value==="optimizer")await measurePerformance()}catch(e){monitorStatus.value.error=String(e);await refreshMonitor()}}
async function stopMonitor(){try{await AppService.StopProcessMonitor();await refreshMonitor()}catch(e){monitorStatus.value.error=String(e)}}
async function toggleMonitor(){if(monitorButtonDisabled.value)return;if(monitorStatus.value.state==="running"){await stopMonitor()}else{await startMonitor()}}
function processEventTime(value:string){try{return new Date(value).toLocaleString()}catch{return value}}
function observedProcessState(names:string[]){
 if(monitorStatus.value.state!=="running")return "未监控";
 const found=monitorStatus.value.activeProcesses?.some(p=>names.includes(p.processName));
 return found?"已观察到":"未观察到";
}
async function applyPriority(pid:number){
 priorityBusyPid.value=pid;priorityMessage.value="";
 try{await AppService.ApplyACEProcessPriority(pid);priorityMessage.value="已调整为低（IDLE）优先级；原值已保存，可随时恢复。";await measurePerformance()}
 catch(e){priorityMessage.value="调整失败："+String(e)}
 finally{priorityBusyPid.value=0}
}
async function restorePriority(pid:number){
 priorityBusyPid.value=pid;priorityMessage.value="";
 try{await AppService.RestoreACEProcessPriority(pid);priorityMessage.value="已执行优先级恢复检查。";await measurePerformance()}
 catch(e){priorityMessage.value="恢复失败："+String(e)}
 finally{priorityBusyPid.value=0}
}
function priorityClassLabel(value:number){
 const labels:Record<number,string>={64:"低（IDLE）",32:"正常",128:"高",256:"实时",32768:"高于正常",16384:"低于正常"};
 return labels[value]||"未知（"+value+"）";
}
function measurementFor(pid:number){return performanceMeasurements.value.find(x=>x.processId===pid)}
function currentPriorityLabel(pid:number){
 const item=measurementFor(pid);
 if(!item)return "尚未读取";
 if(item.priorityError)return "读取失败："+item.priorityError;
 if(!item.priorityClass)return "尚未取得优先级";
 return priorityClassLabel(item.priorityClass);
}
async function measurePerformance(){
 performanceLoading.value=true;performanceError.value="";
 try{performanceMeasurements.value=await AppService.MeasureACEPerformance()}
 catch(e){performanceError.value=String(e)}
 finally{performanceLoading.value=false}
}
function bytesPerSecond(value:number){return (value/1024/1024).toFixed(2)+" MB/s"}
function savePerformanceBaseline(){
 performanceBaseline.value=performanceMeasurements.value.filter(x=>!x.error).map(x=>({...x}));
 baselineCapturedAt.value=new Date().toISOString();
}
function performanceComparison(item:PerformanceMeasurement){
 const baseline=performanceBaseline.value.find(x=>x.processId===item.processId&&x.processIdentity===item.processIdentity);
 if(!baseline)return "无匹配进程基线";
 const cpu=item.cpuPercent-baseline.cpuPercent;
 const read=item.readBytesPerSecond-baseline.readBytesPerSecond;
 const write=item.writeBytesPerSecond-baseline.writeBytesPerSecond;
 const signed=(v:number)=>(v>=0?"+":"")+v.toFixed(1);
 return "相对基线：CPU "+signed(cpu)+" 个百分点；读取 I/O "+signed(read/1024/1024)+" MB/s；写入 I/O "+signed(write/1024/1024)+" MB/s";
}
async function saveGeneralSettings(){saving.value=true;settingsMessage.value="";try{await AppService.SetMonitorAutoStart(autoStartMonitor.value);await AppService.SetLaunchAtLogin(launchAtLogin.value);await AppService.SetMinimizeToTray(minimizeToTray.value);settingsMessage.value="常规设置已保存";settingsError.value=false}catch(e){settingsMessage.value="保存失败："+String(e);settingsError.value=true}finally{saving.value=false}}
async function saveLogSettings(){saving.value=true;settingsMessage.value="";try{await AppService.SetLogRetentionDays(retentionDays.value);settingsMessage.value="日志设置已保存";settingsError.value=false}catch(e){settingsMessage.value="保存失败："+String(e);settingsError.value=true}finally{saving.value=false}}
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
  await AppService.SetACEInstanceVerification(item.path,next);
  item.manuallyVerified=next;
  item.verifiedAt=next?new Date().toISOString():"";
 }catch(e){scanError.value="更新人工核验状态失败："+String(e)}
}

async function copyPath(path:string){try{await navigator.clipboard.writeText(path)}catch{scanError.value="复制失败，请手动选择文件路径"}}
</script>
<template>
<div class="app-shell"><aside class="sidebar"><div class="brand"><div class="brand-mark">ACE</div><div><div class="brand-name">ACE Manager</div><div class="brand-subtitle">反作弊实例管理工具</div></div></div><div class="nav-caption">工作区</div><nav class="navigation"><button v-for="item in navItems" :key="item.key" class="nav-item" :class="{active:activePage===item.key}" @click="activePage=item.key"><span class="nav-icon">{{item.icon}}</span><span class="nav-label">{{item.label}}</span><span v-if="item.hint" class="nav-hint">{{item.hint}}</span></button></nav><div class="sidebar-bottom"><div class="connection-indicator"><span></span>本地运行</div><div class="version-label">ACE Manager · v0.1.0-dev</div></div></aside>
<main class="main-area"><header class="topbar"><div><div class="eyebrow">ACE MANAGER / WORKSPACE</div><h1>{{pageTitle}}</h1></div><div class="topbar-status"><span class="status-dot"></span>本地只读扫描</div></header>
<section v-if="activePage==='overview'" class="content"><div class="welcome-panel"><div><div class="welcome-kicker">PROJECT STATUS</div><h2>ACE 实例发现功能正在接入</h2><p>当前阶段提供本地文件发现、PE 文件头检查、SHA-256 计算和系统签名状态读取。扫描不会启动、终止或修改 ACE 文件与服务。</p></div><div class="welcome-symbol">ACE</div></div><div class="section-heading"><div><h2>功能模块</h2><p>仅展示当前实际开发状态。</p></div></div><div class="module-grid"><article class="module-card"><div class="module-icon blue">▣</div><div class="module-meta"><span class="state-tag current">阶段 2</span></div><h3>ACE 实例管理</h3><p>支持默认目录与自定义目录扫描，展示候选文件的哈希和签名证据。</p><button class="text-action" @click="activePage='instances'">打开实例管理 →</button></article><article class="module-card"><div class="module-icon violet">⌁</div><div class="module-meta"><span class="state-tag planned">后续阶段</span></div><h3>进程监控</h3><p>后续接入进程启动与退出事件，提供实时状态和诊断记录。</p><button class="text-action" @click="activePage='monitor'">查看模块 →</button></article><article class="module-card"><div class="module-icon amber">◈</div><div class="module-meta"><span class="state-tag planned">后续阶段</span></div><h3>性能优化</h3><p>先采集基准数据，再研究可逆的 CPU 与磁盘调度策略。</p><button class="text-action" @click="activePage='optimizer'">查看模块 →</button></article></div><div class="notice-panel"><div class="notice-icon">i</div><div><strong>安全边界</strong><p>扫描只读取文件内容和元数据，不会自动启动、终止、替换或修改 ACE 服务和驱动，也不会绕过反作弊校验。</p></div></div></section>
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
<div class="section-heading"><div><h2>日志管理</h2><p>日志文件与保留策略。</p></div></div>
<article class="settings-card">
<div class="setting-row"><div class="setting-copy"><h3>日志保留天数</h3><p>超出保留期限的历史日志会在应用启动及更新保留设置时自动清理。</p></div><select v-model.number="retentionDays" class="retention-select"><option :value="7">7 天</option><option :value="15">15 天</option><option :value="30">30 天</option><option :value="60">60 天</option><option :value="90">90 天</option><option :value="180">180 天</option><option :value="365">365 天</option><option :value="0">永久保留</option></select></div>
<div class="setting-divider"></div>
<div class="setting-row"><div class="setting-copy"><h3>日志文件位置</h3><p>所有模块共用一个按日期命名的日志文件。</p></div><code class="path-value">{{logDirectory||"读取中…"}}</code></div>
<div class="setting-divider"></div>
<div class="setting-row"><div class="setting-copy"><h3>日志命名规则</h3><p>每天自动创建一个新文件。</p></div><code class="path-value">ACE-Manager-YYYY-MM-DD.log</code></div>
<div class="settings-actions"><span class="save-message" :class="{error:settingsError}">{{settingsMessage}}</span><button class="primary-button" :disabled="saving" @click="saveLogSettings">{{saving?"保存中…":"保存日志设置"}}</button></div>
</article></section>
<section v-else-if="activePage==='monitor'" class="content monitor-content"><div class="section-heading instance-heading"><div><h2>进程生命周期监控</h2><p>通过临时 WMI 事件订阅观察 Riot、League 与 ACE 相关进程，不创建永久订阅。</p></div><div class="monitor-actions"><button class="primary-button" :disabled="monitorButtonDisabled" @click="toggleMonitor">{{monitorButtonLabel}}</button></div></div><article class="settings-card monitor-summary"><div class="setting-row"><div class="setting-copy"><h3>监听状态</h3><p>仅记录匹配的进程启动与退出事件；不启动或终止任何游戏或 ACE 进程。</p></div><span class="monitor-state" :class="monitorStatus.state">{{monitorStatus.state==='running'?'正在监听':monitorStatus.state==='starting'?'正在启动':monitorStatus.state==='stopping'?'正在停止':monitorStatus.state==='error'?'监听异常':'已停止'}}</span></div><div v-if="monitorStatus.startedAt" class="monitor-meta">启动时间：{{processEventTime(monitorStatus.startedAt)}} · 已记录 {{monitorStatus.events.length}} 条事件</div><div v-if="monitorStatus.error" class="error-panel">{{monitorStatus.error}}</div></article><article class="settings-card launch-evidence"><div class="launch-evidence-grid"><div><span>客户端活动</span><strong>{{observedProcessState(["RiotClientServices.exe","RiotClientUx.exe","LeagueClient.exe","LeagueClientUx.exe"])}}</strong></div><div><span>游戏主进程</span><strong>{{observedProcessState(["League of Legends.exe"])}}</strong></div><div><span>ACE 用户态进程</span><strong>{{observedProcessState(["SGuard64.exe"])}}</strong></div><div><span>ACE 服务相关进程</span><strong>{{observedProcessState(["SGuardSvc64.exe"])}}</strong></div><div><span>ACE 初始化状态</span><strong>未知</strong></div></div><p>这些状态仅表示监控观察到的进程证据。进程存在不能证明 ACE 驱动已加载或初始化成功。</p></article><div class="section-heading"><div><h2>当前观察到的进程</h2><p>启动时快照与本次监听捕获的启动事件合并；退出事件按 PID 和进程名移除。</p></div></div><div v-if="monitorStatus.activeProcesses?.length" class="event-list"><article v-for="(event,index) in monitorStatus.activeProcesses" :key="event.processId+'-'+event.processName+'-'+index" class="event-card"><div class="event-card-top"><span class="event-kind snapshot">当前存在</span><strong>{{event.processName}}</strong><time>PID {{event.processId}}</time></div><div class="event-details"><span>父 PID：{{event.parentProcessId}} {{event.parentProcessName||''}}</span><span>映像路径：{{event.executablePath||'无法读取'}}</span></div></article></div><div v-else class="empty-state">当前没有观察到目标进程。</div><div class="section-heading"><div><h2>事件历史</h2><p>最多保留最近 1000 条事件，应用退出时自动停止监听。</p></div></div><div v-if="monitorStatus.events.length" class="event-list"><article v-for="(event,index) in [...monitorStatus.events].reverse()" :key="event.processId+'-'+event.timestamp+'-'+index" class="event-card"><div class="event-card-top"><span class="event-kind" :class="event.type">{{event.type==='start'?'进程启动':event.type==='stop'?'进程退出':'监控启动时已存在'}}</span><strong>{{event.processName}}</strong><time>{{processEventTime(event.timestamp)}}</time></div><div class="event-details"><span>PID：{{event.processId}}</span><span>父 PID：{{event.parentProcessId}} {{event.parentProcessName||''}}</span><span>父进程路径：{{event.parentExecutablePath||'无法读取'}}</span><span>映像路径：{{event.executablePath||'事件发生时无法读取'}}</span></div></article></div><div v-else class="empty-state">尚无进程事件。启动监控后，符合筛选条件的 Riot、League 和 ACE 进程事件会显示在这里。</div><div class="notice-panel"><div class="notice-icon">i</div><div><strong>监控范围与限制</strong><p>后台 Riot 活动不等于游戏已启动；单条进程事件不构成 ACE 初始化成功证据。后续阶段会结合父子进程、映像路径和完整启动时间线进行关联分析。</p></div></div></section>
<section v-else-if="activePage==='optimizer'" class="content optimizer-content"><div class="section-heading instance-heading"><div><h2>性能基线采集</h2><p>先记录 ACE 进程 CPU 时间与进程级 I/O 计数器，再决定是否需要可撤销的优化。</p></div><button class="primary-button" :disabled="performanceLoading||monitorStatus.state!=='running'" @click="measurePerformance">{{performanceLoading?"采样中…":"采集约 1 秒基线"}}</button><button class="secondary-button" :disabled="performanceLoading||!performanceMeasurements.some(x=>!x.error)" @click="savePerformanceBaseline">设为对照基线</button></div><article class="notice-panel"><div class="notice-icon">i</div><div><strong>只读测量</strong><p>本功能只读取 Windows 进程 CPU 时间和进程级 I/O 计数器。下方优先级调整需用户手动点击，原始优先级会持久化记录并在应用退出或下次启动时尝试恢复；不会修改 CPU 亲和性、磁盘 I/O 优先级、服务或驱动。</p></div></article><article class="settings-card priority-card"><div class="setting-row"><div class="setting-copy"><h3>可选进程优先级调整</h3><p>仅对当前监控到且已人工核验、路径与哈希一致的 SGuard64.exe 开放；点击后按需请求管理员辅助进程授权，主界面始终保持普通权限，不会自动应用。可能影响 ACE 调度行为，建议先记录基线并在非对局环境测试。</p></div><span class="scan-scope">默认不修改</span></div><div v-if="monitorStatus.activeProcesses?.some(p=>p.processName.toLowerCase()==='sguard64.exe'||p.processName.toLowerCase()==='sguardsvc64.exe')" class="priority-process-list"><div v-for="proc in monitorStatus.activeProcesses.filter(p=>p.processName.toLowerCase()==='sguard64.exe'||p.processName.toLowerCase()==='sguardsvc64.exe')" :key="proc.processId" class="priority-process"><div><strong>{{proc.processName}} · PID {{proc.processId}}</strong><code>{{proc.executablePath||"无法读取映像路径"}}</code><span>当前优先级：{{currentPriorityLabel(proc.processId)}}</span><template v-if="measurementFor(proc.processId)"><span class="evidence-note">性能采样：{{measurementFor(proc.processId)?.error?"失败":"已完成"}}</span><div v-if="measurementFor(proc.processId)?.error" class="error-panel">{{measurementFor(proc.processId)?.error}}</div><div v-else><div class="evidence-row"><span>CPU 使用率</span><code>{{measurementFor(proc.processId)?.cpuPercent.toFixed(1)}}%（单核基准）</code></div><div class="evidence-row"><span>I/O 读取 / 写入</span><code>{{measurementFor(proc.processId)?.ioAvailable?bytesPerSecond(measurementFor(proc.processId)!.readBytesPerSecond)+" / "+bytesPerSecond(measurementFor(proc.processId)!.writeBytesPerSecond):"不可读取："+(measurementFor(proc.processId)?.ioError||"系统未提供")}}</code></div><div class="evidence-row"><span>读取 / 写入操作</span><code>{{measurementFor(proc.processId)?.ioAvailable?measurementFor(proc.processId)!.readOperationsPerSecond.toFixed(1)+" / "+measurementFor(proc.processId)!.writeOperationsPerSecond.toFixed(1)+" 次/秒":"不可读取"}}</code></div><div class="evidence-row"><span>采样时间</span><code>{{measurementFor(proc.processId)?.measuredAt?processEventTime(measurementFor(proc.processId)!.measuredAt):"无有效样本"}}</code></div></div></template><span v-if="proc.processName.toLowerCase()==='sguardsvc64.exe'" class="evidence-note">ACE 服务进程仅供观察，不开放优先级调整。</span></div><div class="priority-actions"><template v-if="proc.processName.toLowerCase()==='sguard64.exe'"><button class="secondary-button" :disabled="priorityBusyPid!==0||!measurementFor(proc.processId)||!!measurementFor(proc.processId)?.priorityError||(measurementFor(proc.processId)?.priorityClass===64&&!measurementFor(proc.processId)?.priorityManaged)" @click="measurementFor(proc.processId)?.priorityManaged?restorePriority(proc.processId):applyPriority(proc.processId)">{{measurementFor(proc.processId)?.priorityManaged?"恢复原优先级":"设为低优先级"}}</button></template><span v-else class="state-tag">只读</span></div></div></div><div v-else class="empty-state">尚未观察到可调整的 ACE 进程。请先启动进程监控。</div><div v-if="priorityMessage" class="save-message">{{priorityMessage}}</div></article><div v-if="performanceError" class="error-panel">{{performanceError}}</div><div v-if="baselineCapturedAt" class="monitor-meta">对照基线保存时间：{{processEventTime(baselineCapturedAt)}} · {{performanceBaseline.length}} 个进程样本</div><div v-if="performanceMeasurements.length===0" class="empty-state">尚未采集性能数据。每个进程的性能结果会显示在上方同一条进程记录中，不再重复列出。</div><p class="evidence-note">CPU 使用率按单个逻辑处理器为 100% 计算，多线程负载可能超过 100%。进程 I/O 计数器不等同于物理磁盘吞吐量；单次短采样不能代表整局游戏表现，应在相同场景下重复采样并比较。</p></section><section v-else class="content placeholder-content"><div class="placeholder-card"><div class="placeholder-symbol">◈</div><span class="state-tag planned">后续阶段</span><h2>{{pageTitle}}</h2><p>模块仍在开发中。</p><button class="secondary-button" @click="activePage='overview'">返回概览</button></div></section>
</main></div></template>