<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { AppService } from "../bindings/github.com/dongguo4812/ACE-Manager";

type PageKey = "overview" | "instances" | "monitor" | "optimizer" | "settings";
const activePage = ref<PageKey>("overview");
const retentionDays = ref(30);
const logDirectory = ref("");
const saving = ref(false);
const settingsMessage = ref("");
const settingsError = ref(false);

const pageTitle = computed(() => ({
  overview: "运行概览", instances: "ACE 实例", monitor: "进程监控",
  optimizer: "性能优化", settings: "日志与设置"
}[activePage.value]));

const navItems: { key: PageKey; label: string; icon: string; hint?: string }[] = [
  { key: "overview", label: "概览", icon: "◫" },
  { key: "instances", label: "ACE 实例", icon: "▣", hint: "开发中" },
  { key: "monitor", label: "进程监控", icon: "⌁", hint: "开发中" },
  { key: "optimizer", label: "性能优化", icon: "◈", hint: "开发中" },
  { key: "settings", label: "日志与设置", icon: "⚙" }
];

onMounted(async () => {
  try {
    const settings = await AppService.GetLogSettings();
    retentionDays.value = settings.retentionDays;
    logDirectory.value = settings.logDirectory;
  } catch (error) {
    console.error("加载日志设置失败", error);
  }
});

async function saveLogSettings() {
  saving.value = true;
  settingsMessage.value = "";
  try {
    await AppService.SetLogRetentionDays(retentionDays.value);
    settingsMessage.value = "日志保留设置已保存";
    settingsError.value = false;
  } catch (error) {
    settingsMessage.value = "保存失败：" + String(error);
    settingsError.value = true;
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <div class="app-shell">
    <aside class="sidebar">
      <div class="brand">
        <div class="brand-mark">ACE</div>
        <div><div class="brand-name">ACE Manager</div><div class="brand-subtitle">反作弊实例管理工具</div></div>
      </div>
      <div class="nav-caption">工作区</div>
      <nav class="navigation">
        <button v-for="item in navItems" :key="item.key" class="nav-item"
          :class="{ active: activePage === item.key }" @click="activePage = item.key">
          <span class="nav-icon">{{ item.icon }}</span>
          <span class="nav-label">{{ item.label }}</span>
          <span v-if="item.hint" class="nav-hint">{{ item.hint }}</span>
        </button>
      </nav>
      <div class="sidebar-bottom">
        <div class="connection-indicator"><span></span> 本地运行</div>
        <div class="version-label">ACE Manager · v0.1.0-dev</div>
      </div>
    </aside>

    <main class="main-area">
      <header class="topbar">
        <div><div class="eyebrow">ACE MANAGER / WORKSPACE</div><h1>{{ pageTitle }}</h1></div>
        <div class="topbar-status"><span class="status-dot"></span> 基础架构开发阶段</div>
      </header>

      <section v-if="activePage === 'overview'" class="content">
        <div class="welcome-panel">
          <div>
            <div class="welcome-kicker">PROJECT STATUS</div>
            <h2>桌面客户端基础架构正在搭建</h2>
            <p>当前版本先建立稳定的桌面框架、日志系统和设置持久化。ACE 识别、进程监控与优化功能会在后续阶段逐步接入。</p>
          </div>
          <div class="welcome-symbol">ACE</div>
        </div>
        <div class="section-heading"><div><h2>功能模块</h2><p>仅展示当前实际开发状态，不把规划中的能力标记为已完成。</p></div></div>
        <div class="module-grid">
          <article class="module-card">
            <div class="module-icon blue">▣</div><div class="module-meta"><span class="state-tag current">基础架构</span></div>
            <h3>ACE 实例管理</h3><p>目录扫描与文件校验逻辑已有 CLI 原型，桌面接入尚未完成。</p>
            <button class="text-action" @click="activePage = 'instances'">查看模块 <span>→</span></button>
          </article>
          <article class="module-card">
            <div class="module-icon violet">⌁</div><div class="module-meta"><span class="state-tag planned">下一阶段</span></div>
            <h3>进程监控</h3><p>已有临时 WMI 事件监听原型，等待整合应用生命周期与事件历史。</p>
            <button class="text-action" @click="activePage = 'monitor'">查看模块 <span>→</span></button>
          </article>
          <article class="module-card">
            <div class="module-icon amber">◈</div><div class="module-meta"><span class="state-tag planned">后续阶段</span></div>
            <h3>性能优化</h3><p>先采集基准数据，再研究可逆的 CPU 与磁盘调度策略。</p>
            <button class="text-action" @click="activePage = 'optimizer'">查看模块 <span>→</span></button>
          </article>
        </div>
        <div class="notice-panel"><div class="notice-icon">i</div><div><strong>安全边界</strong><p>当前客户端不会自动启动、终止、替换或修改 ACE 服务和驱动，也不会绕过反作弊校验。</p></div></div>
      </section>

      <section v-else-if="activePage === 'settings'" class="content settings-content">
        <div class="section-heading"><div><h2>日志管理</h2><p>统一日志文件，按日期创建，不按功能模块拆分文件。</p></div></div>
        <article class="settings-card">
          <div class="setting-row">
            <div class="setting-copy"><h3>日志保留天数</h3><p>超出保留期限的历史日志会在应用启动及更新保留设置时自动清理。</p></div>
            <select v-model.number="retentionDays" class="retention-select">
              <option :value="7">7 天</option><option :value="15">15 天</option><option :value="30">30 天</option>
              <option :value="60">60 天</option><option :value="90">90 天</option><option :value="180">180 天</option>
              <option :value="365">365 天</option><option :value="0">永久保留</option>
            </select>
          </div>
          <div class="setting-divider"></div>
          <div class="setting-row">
            <div class="setting-copy"><h3>日志文件位置</h3><p>所有模块共用一个按日期命名的日志文件。</p></div>
            <code class="path-value">{{ logDirectory || "读取中…" }}</code>
          </div>
          <div class="setting-divider"></div>
          <div class="setting-row">
            <div class="setting-copy"><h3>日志命名规则</h3><p>每天自动创建一个新文件。</p></div>
            <code class="path-value">ACE-Manager-YYYY-MM-DD.log</code>
          </div>
          <div class="settings-actions">
            <span class="save-message" :class="{ error: settingsError }">{{ settingsMessage }}</span>
            <button class="primary-button" :disabled="saving" @click="saveLogSettings">{{ saving ? "保存中…" : "保存设置" }}</button>
          </div>
        </article>
      </section>

      <section v-else class="content placeholder-content">
        <div class="placeholder-card">
          <div class="placeholder-symbol">{{ activePage === "instances" ? "▣" : activePage === "monitor" ? "⌁" : "◈" }}</div>
          <span class="state-tag planned">尚未接入桌面客户端</span>
          <h2>{{ pageTitle }}</h2>
          <p v-if="activePage === 'instances'">下一步将把现有 ACE 扫描原型接入桌面服务，并完善文件签名与实例身份验证。</p>
          <p v-else-if="activePage === 'monitor'">后续将把 WMI 进程事件监听接入应用生命周期，提供实时状态、事件记录和诊断日志。</p>
          <p v-else>性能优化将在完成基准采集与风险评估后开发。所有调整都必须支持恢复，不会默认修改系统状态。</p>
          <button class="secondary-button" @click="activePage = 'overview'">返回概览</button>
        </div>
      </section>
    </main>
  </div>
</template>
