# ACE Manager 架构说明

## 项目结构与职责

- `main.go`：Wails 桌面程序入口、窗口与系统托盘生命周期，以及前端静态资源嵌入；保持在仓库根目录以满足 Wails 项目入口和 `go:embed` 路径约束。
- `internal/app/`：桌面应用服务及其测试，负责设置、ACE 扫描与核验、进程监控、优先级策略和版本检查；不承担窗口渲染。
- `internal/ace/`：ACE 候选文件扫描、PE 检查、哈希和签名证据读取。
- `internal/elevation/`：按需启动并复用管理员 Helper，承载需要提升权限的受限操作。
- `internal/processwatch/`：桌面应用使用的原生 Go WMI/COM 进程生命周期监听。
- `internal/monitor/` 与 `scripts/diagnostics/`：独立 CLI 诊断观察器，不参与桌面应用的常驻监控。
- `internal/priority/`、`internal/autostart/`、`internal/singleinstance/`、`internal/logging/`：分别负责进程优先级、登录自启、单实例和日志。
- `cmd/ace-manager/`：独立命令行扫描/观察入口。
- `frontend/`：Vue 与 TypeScript 界面；`build/`：Wails 与构建任务配置；`installer/`：安装器；`scripts/`：开发和构建辅助脚本；`docs/`：项目文档。

根目录只保留 Wails 必需的 `main.go`；应用服务实现与测试归入 `internal/app/`。

## 当前实现边界

桌面进程监控在管理员 Helper 内直接使用 Go 的 COM/WMI 接口订阅 `Win32_ProcessStartTrace` 和 `Win32_ProcessStopTrace`，不再为常驻监控启动 PowerShell 子进程。监听只筛选 Riot、League 和 ACE 的七类目标进程；进程映像路径通过 Windows 进程 API 查询，初始快照及定期校准使用 Toolhelp 进程快照。停止监控时释放 WMI 事件源并退出监听线程。

`internal/monitor/` 保留给 `task watch` 使用的独立 CLI 诊断流程，不属于桌面应用常驻监控链路。ACE 文件扫描仍由 `internal/ace/` 实现；签名证据读取仅在扫描发现候选文件时按需执行。

## 技术决策与参考项目

- **桌面框架：** 使用 Wails v3.2.0 官方 Vue、TypeScript、Vite 模板。Go 负责系统集成和应用服务，Vue 负责界面展示。
- **进程事件：** 桌面端直接订阅 Windows WMI 进程启动/退出事件，避免为常驻监听额外驻留 PowerShell 运行时。
- **ACE 行为研究：** LeaguePal 是 Electron + Vue 项目。其进程观察、ACE 路径配置和监控界面可作为参考，但不照搬其中的进程优先级和 CPU 亲和性假设。
- **启动顺序研究：** game.launcher.iWonder 已归档。其启动脚本及明确提示的 WeGame 兼容性警告仅作为历史证据，不视为当前受支持的实现方案。

## 日志设计

日志实现位于 `internal/logging/`，运行时日志文件写入项目运行目录下的 `logs/` 文件夹。日志文件格式、按本地日期命名、保留天数设置和过期清理行为由现有日志模块统一管理；目录整理与性能优化不改变这些行为。

## 安全约束

- 不得将终止、挂起、禁用、替换、修补或重新配置 ACE 服务、驱动作为捷径。
- 不得仅凭进程名称判断当前活动的 ACE 实例；应核验可执行文件路径，并结合服务或其他进程证据。
- 文件存在、PE 文件头、SHA-256 或 Authenticode 验证结果，单独都不足以证明该实例正在运行或与当前环境兼容。
- 对未知或无法访问的状态，应明确报告为“未知”，不得当作验证成功。
- 所有会改变系统状态的优化操作，都必须由用户明确触发、记录原始状态，并提供回滚方式。

## 开发阶段

各阶段及验收标准请参阅 [开发路线图](development-roadmap.md)。
