# 版本检查与更新

## 应用内检查

设置 → 版本更新 → 检查更新，会请求 GitHub 仓库的最新正式 Release：

`https://github.com/dongguo4812/ACE-Manager/releases/latest`

应用展示当前版本、最新版本、发布时间和 Release 更新说明。发现新版本时，用户可以自行打开 GitHub 下载页面。网络错误会显示在设置页，可稍后重试。

## 版本规则

- 当前应用版本由根目录 `main.go` 中的 `appVersion` 提供，并与 `build/config.yml` 的产品版本保持一致。
- 正式版本使用语义化版本号，例如 `0.1.0`；Git 标签使用 `v0.1.0`。
- 只检查非草稿、非预发布的 GitHub Release。
- GitHub 尚未创建正式 Release 时，界面显示“尚未发布正式版本”，不把开发构建误报为更新。

## 发布流程

1. 更新 `main.go` 的 `appVersion` 和 `build/config.yml` 的版本号。
2. 完成 Windows CI 和目标环境验收。
3. 创建对应版本标签并构建 Windows 发布包。
4. 在 GitHub 创建正式 Release，附上安装包/可执行文件和更新说明。
5. 用户通过应用内更新检查进入 Release 页面，自行下载并安装。

## 安全边界

当前实现只检查版本并打开官方仓库 Release 页面，不会自动下载、执行安装程序、覆盖运行中的 EXE 或请求管理员权限。自动下载与静默安装不在本次功能范围内。
