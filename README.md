# ACE Manager

ACE Manager 是一款面向 Windows 10 及更高版本（x64）的 ACE（AntiCheatExpert）实例管理与进程监控桌面工具。

## 功能

- **ACE 实例管理**：扫描常见游戏目录或用户指定目录，识别 `SGuard64.exe`，查看文件版本、SHA-256、PE 信息和 Authenticode 签名状态；支持多实例管理及人工核验标记。
- **进程监控**：观察 Riot、League、SGuard64、SGuardSvc64 等相关进程的启动、退出和当前状态，记录 PID、父 PID、映像路径及时间。
- **ACE 启动联动**：监测到 Riot 客户端会话后，根据 Riot/父进程路径动态定位对应游戏目录，并尝试启动该目录中的 ACE；对同一会话去重，不会结束其他 ACE 进程。
- **可选优先级调整**：对路径与文件哈希匹配且已人工核验的目标进程，允许用户手动调整进程优先级；保存原值并提供恢复机制。不会默认修改优先级。
- **常规设置**：支持启动时自动开启进程监控、Windows 登录时启动、最小化到系统托盘。
- **日志管理**：按日期记录日志，支持保留天数设置。
- **版本检查**：从 GitHub Releases 检查正式版本，并打开对应发布页；当前版本检查不会自动下载或覆盖程序。
- **单实例运行**：阻止同一用户会话中重复启动多个 GUI 实例。

## 安全边界

- 主界面默认以当前用户权限运行。只有调用需要管理员权限的操作时，才通过 Windows UAC 启动独立的管理员 Helper；已授权的 Helper 可供后续受限操作复用。
- 不绕过 UAC，不通过驱动注入、终止进程或修改反作弊驱动来实现功能。
- 不自动终止、禁用、替换或修补 ACE 组件、服务和驱动。
- 进程被观察到或启动请求成功，不代表 ACE 服务、驱动或游戏初始化已经成功。
- 人工核验仅表示用户自行检查确认，不代表 ACE 官方认证。

## 下载与运行

正式版本通过 [GitHub Releases](https://github.com/dongguo4812/ACE-Manager/releases) 发布。

每个 Tag 发布 **Windows x64 ZIP 解压版** 和 **EXE 安装版** 两种下载方式，并分别提供 SHA-256 校验文件。ZIP 解压后直接运行 `ACE-Manager.exe`，适合便携使用；EXE 安装版会启动安装向导，默认安装到当前用户的本地程序目录，可选择桌面快捷方式，并提供开始菜单入口和正常卸载功能。安装器默认不需要管理员权限。两种方式都不需要安装 Go、Node.js 或开发工具。开机/登录自启等行为应在目标电脑的实际部署环境中验证。

运行要求：
- Windows 10 或更高版本，Windows x64。
- Windows WebView2 Runtime（Windows 10/11 通常已提供；若系统提示缺失，请按 Microsoft 官方说明安装）。

应用设置保存在当前用户配置目录下的 `ACE Manager` 文件夹。日志写入应用运行目录下的 `logs` 文件夹。

## 开发环境

- Go 1.26.0 或更高版本（推荐 1.27.5）
- Node.js 22.12.0 或更高版本（推荐 22.14.0）
- npm 10.9.0 或更高版本
- Windows x64
- Task；Wails CLI 3.2.0 由项目初始化脚本安装到 `.tools/bin`

项目会复用系统已安装的 Go、Node.js 和 npm，不会重复安装或覆盖它们。

开发环境准备脚本仅供项目开发者使用，可在 PowerShell 中执行 `scripts/development/setup.ps1`。脚本会复用符合版本要求的系统 Go、Node.js 和 npm；缺少必要环境时可通过 Windows `winget` 安装，并将 Task/Wails 等项目工具放在项目 `.tools` 目录。

启动桌面开发环境：

```powershell
task dev
```

常用命令：

```powershell
task test          # Go 自动化测试
task generate:bindings
task build         # Windows 正式构建
task scan          # ACE 候选实例扫描 CLI
task watch         # 进程观察 CLI
task cli:build     # 构建独立 CLI 原型
```

## 从 Tag 发布

发布工作流监听形如 `v0.1.0` 的 Git Tag，在 Windows x64 runner 上执行 Go 测试、生成 Wails 绑定、构建生产前端和 GUI EXE，然后创建 GitHub Release 并上传便携 ZIP 与 SHA-256 文件。

建议发布步骤：

1. 将准备发布的提交合并到默认分支 `master`，确认合并后的最新提交 CI 成功，且目标 Windows 电脑已完成对应功能验收。
2. 确认 `main.go`、`build/config.yml` 与 `frontend/package.json` 的版本号一致。
3. 创建并推送版本 Tag，例如 `v0.1.0`。
4. 等待 Release 工作流完成，检查 ZIP、SHA-256 文件及 Release 说明。
5. 在干净的 Windows 环境中解压并启动发布包，验证退出、托盘、日志目录和登录自启等部署行为。

Tag 示例：

```powershell
git tag -a v0.1.0 -m "ACE Manager v0.1.0"
git push origin v0.1.0
```

请勿在 CI 未通过或尚未完成功能验收时创建正式 Tag。

## 项目文档

- [开发路线图](docs/development-roadmap.md)
- [架构说明](docs/architecture.md)
- [进程优先级管理说明](docs/priority-management.md)
