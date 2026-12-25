# ACE 启动链路研究记录

本文只记录公开项目代码能够直接支持的事实、第三方项目的自述和仍待 Windows 实机验证的假设。第三方脚本不是腾讯官方规范，不把它们的结论当作 ACE 内部机制。

## 研究目标

在实现任何 ACE 启动管理之前，先回答以下问题：

1. 不同游戏和启动器实际使用的 ACE 文件路径是什么？
2. Riot、League、游戏主程序与 ACE 进程的可重复启动顺序是什么？
3. `SGuard64.exe` 与 `SGuardSvc64.exe` 的出现分别能证明什么？
4. WeGame 是否会结束或重新启动预先运行的 ACE 进程？
5. 如何区分进程已创建、服务已运行、驱动已加载与 ACE 初始化成功？

## 公开项目代码观察

### LeaguePal

参考：[src/antiCheatExpert/index.ts](https://github.com/chujian77/LeaguePal/blob/master/src/antiCheatExpert/index.ts)

可从代码直接确认：

- 监听器使用动态 WMI `Win32_ProcessStartTrace`，目标触发进程为 `RiotClientServices.exe` 和 `LeagueClient.exe`。
- 同时每 1 秒轮询 `LeagueClient.exe`，作为 WMI 监听的兜底。
- 触发后尝试预启动配置路径下的 `SGuard64.exe`。
- 预启动前通过进程名查找是否已有 `SGuard64`；只要发现同名进程就跳过，没有核对该进程的实际映像路径。
- 代码中的 `exec` 回调只在命令失败时记录警告；函数返回 true 表示已发送启动命令，不代表 ACE 已初始化。
- 该项目还会设置 ACE 进程优先级和处理器亲和性；其“最后一个 E-core”假设不适用于本项目目标 AMD Ryzen 7 5800H，不能照搬。

因此，LeaguePal 可作为进程事件监听与轮询兜底的实现参考，但它的预启动策略不能直接视为官方认可的 ACE 启动流程。

### game.launcher.iWonder

参考：
- [项目 README](https://github.com/ityme/game.launcher.iWonder/blob/main/README.md)
- [LOL 启动脚本](https://github.com/ityme/game.launcher.iWonder/blob/main/core/lol-launcher.ps1)
- [Delta Force 启动脚本](https://github.com/ityme/game.launcher.iWonder/blob/main/core/df-launcher.ps1)

项目 README 明确声明已归档、停止维护。代码观察：

- LOL 脚本按游戏根目录拼接 `Game\\AntiCheatExpert\\SGuard\\x64\\SGuard64.exe`。
- LOL 脚本先等待 `LeagueClient` 与同名 ACE 进程都不存在，再启动该路径的 `SGuard64.exe`，随后再启动客户端；循环中的启动成功条件主要是 ACE 进程名和 LeagueClient 进程名均存在。
- Delta Force 脚本按游戏目录拼接 `DeltaForce\\Binaries\\Win64\\AntiCheatExpert\\SGuard\\x64\\SGuard64.exe`，同样围绕游戏内置 ACE 路径编排启动。
- README 对 WeGame 更新的描述是“疑似”会结束提前启动的 `SGuard64.exe`，再重新启动 `SGuard64.exe` 与 `SGuardSvc64.exe`。这是作者的经验性说明，不是官方保证，也没有独立证据证明每个版本都会如此。

这些脚本通过进程名判断“启动成功”，不足以证明目标路径的进程被实际采用，也不足以证明驱动加载或 ACE 完成初始化。项目已归档，更不能作为当前 WeGame 行为的权威依据。

## 当前结论

1. 本项目采用明确的单游戏路径策略：监测到 `RiotClientServices.exe` 启动/当前存在时，尝试启动 `<游戏根目录>\Game\AntiCheatExpert\SGuard\x64\SGuard64.exe`。
2. ACE 相对路径固定在管理员 Helper 内；游戏根目录不写死盘符或安装目录，而是从触发事件中的 Riot 映像路径、父进程映像路径向上查找。使用监控已经建立的管理员 Helper，不为每次触发重复请求 UAC。
3. 同一 Riot 客户端会话只尝试一次；监控快照确认动态解析出的目标路径 ACE 已运行时跳过。目标文件不存在、无法启动或已在运行都会产生诊断记录。
4. 启动请求成功仅代表 Windows 接受了进程创建请求，不证明 `SGuardSvc64.exe` 已运行、驱动已加载或 ACE 初始化成功。
5. 不终止其他 ACE 进程、不修改服务或驱动；WeGame 是否会随后结束或重启 ACE 仍是待实机验证假设。

## Windows 实机验证计划

1. 确认监控已启动，随后从 WeGame/Riot 启动客户端；验证程序能从实际 Riot/父进程路径解析正确游戏根目录。
2. 验证检测到 `RiotClientServices.exe` 后是否创建动态解析出的游戏目录 `SGuard64.exe` 进程，并核对实际映像路径、PID、父 PID 和时间。
3. 重复触发同一 Riot 会话，确认不会重复启动；在目标 ACE 已经运行时启动 Riot，确认会跳过。
4. 关闭全部 Riot 客户端进程后重新启动，确认新会话可以再次触发。
5. 分别测试目标文件缺失、启动失败等异常，确认日志能说明原因且不会误报 ACE 初始化成功。
6. 观察 WeGame 后续是否结束或重启 ACE；只读记录服务和进程证据，不主动停止、修改服务或驱动。

## 实现边界

- 自动启动以触发本次事件的 `RiotClientServices.exe` 映像路径和父进程映像路径为依据，向上有限层级查找包含 `Game\AntiCheatExpert\SGuard\x64\SGuard64.exe` 的游戏根目录；不写死盘符或 WeGame 安装目录。
- 不终止系统已有 ACE，不修改服务或驱动，不绕过反作弊校验。
- “进程已启动”“服务正在运行”“驱动已加载”“ACE 初始化成功”必须是不同状态；缺乏直接证据时显示“未知”。
