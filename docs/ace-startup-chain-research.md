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

1. 不存在可据此直接实现的、适用于所有游戏/启动器版本的官方 ACE 启动顺序。
2. `SGuard64.exe` 进程出现仅证明某个同名进程存在；必须同时记录实际映像路径、PID、父 PID 和时间。
3. `SGuardSvc64.exe` 出现是另一条独立证据，不能仅凭它与 `SGuard64.exe` 同时出现就宣称驱动或 ACE 初始化成功。
4. WeGame 可能改变进程启动顺序或重启 ACE 的说法目前仍是待验证假设。
5. 任何预启动、抢占、保活、结束进程或修改服务的功能暂不实现。

## Windows 实机验证计划

只进行观察，不改变系统状态：

1. 记录一次正常启动前的进程快照。
2. 从用户主动启动 Riot/WeGame/游戏客户端开始，记录所有相关进程的创建和退出事件。
3. 对每个事件保存 UTC 时间、PID、父 PID、进程名、映像路径；退出事件关联启动时缓存的路径。
4. 只读查询相关 Windows 服务状态和系统事件日志；不启动、停止、重配置服务或驱动。
5. 对比不同启动入口和不同启动器版本的时间线，重复多次，检查顺序是否稳定。
6. 如果路径不可读、事件缺失或样本之间顺序不一致，结论标记为未知，不触发自动化操作。

## 后续实现边界

- 阶段 4 先实现启动会话时间线、进程树关联和只读证据采集。
- 只有在多次 Windows 实机样本可复现，并确认不会干扰启动器自身流程后，才讨论可选启动管理。
- 不终止系统已有 ACE，不强制指定游戏盘实例，不绕过反作弊校验。
- “进程已启动”“服务正在运行”“驱动已加载”“ACE 初始化成功”必须是不同状态；缺乏直接证据时显示“未知”。
