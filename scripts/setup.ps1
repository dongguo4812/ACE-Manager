[CmdletBinding()]
param(
    [ValidateSet("Setup", "Doctor", "Dev", "Build", "Test")]
    [string]$Mode = "Setup"
)

$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$Root = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$ManifestPath = Join-Path $Root "toolchain.json"
$Manifest = Get-Content -LiteralPath $ManifestPath -Raw -Encoding UTF8 | ConvertFrom-Json
$ToolsRoot = Join-Path $Root ".tools"
$GoExe = $null
$NodeExe = $null
$NpmCmd = $null
$TaskExe = $null
$BinRoot = Join-Path $ToolsRoot "bin"
$DownloadRoot = Join-Path $ToolsRoot "downloads"

function Write-Step([string]$Message) {
    Write-Host "[ACE Manager] $Message"
}

function Get-CommandPath([string]$Name) {
    $Command = Get-Command $Name -ErrorAction SilentlyContinue
    if ($Command) { return $Command.Source }
    return $null
}

function Resolve-SystemToolchain {
    $GoCommand = Get-Command "go.exe" -ErrorAction SilentlyContinue
    if (-not $GoCommand) { $GoCommand = Get-Command "go" -ErrorAction SilentlyContinue }
    $NodeCommand = Get-Command "node.exe" -ErrorAction SilentlyContinue
    if (-not $NodeCommand) { $NodeCommand = Get-Command "node" -ErrorAction SilentlyContinue }
    $NpmCommand = Get-Command "npm.cmd" -ErrorAction SilentlyContinue
    if (-not $GoCommand -or -not $NodeCommand -or -not $NpmCommand) {
        throw "未找到系统已安装的 Go、Node.js 或 npm。请先安装它们；ACE Manager 不会重复下载或安装这些运行环境。"
    }

    $script:GoExe = $GoCommand.Source
    $script:NodeExe = $NodeCommand.Source
    $script:NpmCmd = $NpmCommand.Source

    $script:GoVersionText = (& $GoExe version).Trim()
    if ($GoVersionText -notmatch 'go version go([0-9]+\.[0-9]+\.[0-9]+) windows/amd64') {
        throw "无法识别系统 Go 版本：$GoVersionText"
    }
    $GoVersion = [version]$Matches[1]
    $script:GoVersionText = $GoVersionText
    if ($GoVersion -lt [version]$Manifest.minimumVersions.go) {
        throw "系统 Go 版本 $GoVersion 过低，项目最低要求为 1.26.0。不会自动安装或覆盖系统 Go。"
    }

    $script:NodeVersionText = (& $NodeExe --version).Trim().TrimStart([char]"v")
    $NodeVersion = [version]$NodeVersionText
    $script:NodeVersionText = $NodeVersionText
    if ($NodeVersion -lt [version]$Manifest.minimumVersions.node) {
        throw "系统 Node.js 版本 $NodeVersionText 过低，项目最低要求为 22.12.0。不会自动安装或覆盖系统 Node.js。"
    }

    $script:NpmVersionText = (& $NpmCmd --version).Trim()
    $NpmVersion = [version]$NpmVersionText
    $script:NpmVersionText = $NpmVersionText
    if ($NpmVersion -lt [version]$Manifest.minimumVersions.npm) {
        throw "系统 npm 版本 $NpmVersionText 过低，项目最低要求为 10.9.0。不会自动安装或覆盖系统 npm。"
    }

    Write-Step "复用系统 Go：$GoVersionText"
    Write-Step "复用系统 Node.js：v$NodeVersionText"
    Write-Step "复用系统 npm：$NpmVersionText"
}

function Invoke-Checked([string]$File, [string[]]$Arguments, [string]$WorkingDirectory = $Root) {
    Push-Location $WorkingDirectory
    try {
        & $File @Arguments
        if ($LASTEXITCODE -ne 0) { throw "命令执行失败（退出码 $LASTEXITCODE）：$File $($Arguments -join ' ')" }
    }
    finally { Pop-Location }
}

try {
    if ($env:PROCESSOR_ARCHITECTURE -ne "AMD64" -and $env:PROCESSOR_ARCHITEW6432 -ne "AMD64") {
        throw "当前初始化脚本仅支持 Windows x64。"
    }

    New-Item -ItemType Directory -Force -Path $ToolsRoot, $BinRoot | Out-Null
    Resolve-SystemToolchain

    $env:PATH = $BinRoot + ";" + $env:PATH
    $env:GOBIN = $BinRoot

    # 日常开发/测试/构建只解析一次工具链；依赖由对应 Task 任务按锁文件管理。
    # 不在每次 task dev 时重复 tidy、verify、npm ls 或重新生成绑定。
    if ($Mode -eq "Dev") {
        Write-Step "启动 Wails 开发环境（依赖与绑定由开发任务按需处理）..."
        $Port = if ($env:WAILS_VITE_PORT) { $env:WAILS_VITE_PORT } else { "8770" }
        Invoke-Checked $GoExe @("run", "github.com/wailsapp/wails/v3/cmd/wails3@v$($Manifest.recommendedVersions.wails)", "dev", "-config", "./build/config.yml", "-port", $Port)
        exit 0
    }

    if ($Mode -eq "Build") {
        $TaskCommand = Get-Command "task.exe" -ErrorAction SilentlyContinue
        if (-not $TaskCommand) { $TaskCommand = Get-Command "task" -ErrorAction SilentlyContinue }
        if ($TaskCommand) {
            $script:TaskExe = $TaskCommand.Source
            Write-Step "复用系统 Task：$TaskExe"
        }
        else {
            $script:TaskExe = Join-Path $BinRoot "task.exe"
            if (-not (Test-Path $TaskExe)) {
                Write-Step "系统未安装 Task，仅在项目 .tools\\bin 安装 Task。 "
                Invoke-Checked $GoExe @("install", "github.com/go-task/task/v3/cmd/task@v$($Manifest.recommendedVersions.task)")
            }
        }
        Write-Step "由 Windows 构建任务按需准备依赖并构建..."
        Invoke-Checked $TaskExe @("windows:build")
        exit 0
    }

    if ($Mode -eq "Test") {
        Write-Step "运行 Go 自动化测试（不执行重复依赖整理与校验）..."
        $env:CGO_ENABLED = "0"
        Invoke-Checked $GoExe @("test", "./...")
        exit 0
    }

    if ($Mode -eq "Doctor") {
        Write-Step "Go $GoVersionText；Node.js v$NodeVersionText；npm $NpmVersionText"
        if (-not (Test-Path (Join-Path $Root "go.sum"))) { throw "go.sum 不存在；请运行 task setup 生成并锁定 Go 依赖。" }
        if (-not (Test-Path (Join-Path $Root "frontend\package-lock.json"))) { throw "前端 package-lock.json 不存在；请运行 task setup 生成依赖锁文件。" }
        Invoke-Checked $GoExe @("mod", "verify")
        Invoke-Checked $NpmCmd @("ls", "--depth=0") (Join-Path $Root "frontend")
        Write-Step "环境检查通过。"
        exit 0
    }

    Write-Step "整理并下载 Go 模块依赖..."
    $PreviousGoProxy = $env:GOPROXY
    try {
        try {
            Invoke-Checked $GoExe @("mod", "tidy")
        }
        catch {
            Write-Step "Go 模块代理下载失败，临时切换 direct 重试；不会修改系统或用户环境变量。"
            $env:GOPROXY = "direct"
            Invoke-Checked $GoExe @("mod", "tidy")
        }
    }
    finally {
        if ($null -eq $PreviousGoProxy) { Remove-Item Env:GOPROXY -ErrorAction SilentlyContinue }
        else { $env:GOPROXY = $PreviousGoProxy }
    }
    Invoke-Checked $GoExe @("mod", "verify")

    $FrontendRoot = Join-Path $Root "frontend"
    $LockFile = Join-Path $FrontendRoot "package-lock.json"
    $InstalledLock = Join-Path $FrontendRoot "node_modules\.package-lock.json"
    $InstallFrontend = $true
    if ((Test-Path $LockFile) -and (Test-Path $InstalledLock)) {
        $LockTime = (Get-Item -LiteralPath $LockFile).LastWriteTimeUtc
        $ManifestTime = (Get-Item -LiteralPath (Join-Path $FrontendRoot "package.json")).LastWriteTimeUtc
        $InstalledTime = (Get-Item -LiteralPath $InstalledLock).LastWriteTimeUtc
        if ($InstalledTime -ge $LockTime -and $InstalledTime -ge $ManifestTime) {
            & $NpmCmd ls --depth=0 --no-audit
            $InstallFrontend = ($LASTEXITCODE -ne 0)
        }
    }

    if ($InstallFrontend -and (Test-Path $LockFile)) {
        Write-Step "按 package-lock.json 安装/修复前端依赖..."
        try {
            Invoke-Checked $NpmCmd @("ci", "--no-audit", "--no-fund") $FrontendRoot
        }
        catch {
            Write-Step "依赖锁文件与 package.json 不一致，重新生成锁文件并安装..."
            Invoke-Checked $NpmCmd @("install", "--no-audit", "--no-fund") $FrontendRoot
        }
    }
    elseif ($InstallFrontend) {
        Write-Step "首次安装前端依赖并生成 package-lock.json..."
        Invoke-Checked $NpmCmd @("install", "--no-audit", "--no-fund") $FrontendRoot
    }
    else {
        Write-Step "前端依赖与锁文件一致，跳过重复安装。"
    }

    $TaskCommand = Get-Command "task.exe" -ErrorAction SilentlyContinue
    if (-not $TaskCommand) { $TaskCommand = Get-Command "task" -ErrorAction SilentlyContinue }
    if ($TaskCommand) {
        $script:TaskExe = $TaskCommand.Source
        Write-Step "复用系统 Task：$TaskExe"
    }
    else {
        $script:TaskExe = Join-Path $BinRoot "task.exe"
        if (-not (Test-Path $TaskExe)) {
            Write-Step "系统未安装 Task，仅在项目 .tools\\bin 安装 Task。"
            Invoke-Checked $GoExe @("install", "github.com/go-task/task/v3/cmd/task@v$($Manifest.recommendedVersions.task)")
        }
        else {
            Write-Step "复用项目内 Task：$TaskExe"
        }
    }

    Write-Step "生成 Wails 3.2.0 前端绑定..."
    Invoke-Checked $GoExe @("run", "github.com/wailsapp/wails/v3/cmd/wails3@v$($Manifest.recommendedVersions.wails)", "generate", "bindings", "-ts", "-clean=true")

    Write-Step "初始化完成。Go、Node.js、npm 复用系统已有安装；仅 Task（系统缺少时）和缓存使用 .tools 目录。"
    Write-Step "首次初始化生成的 go.sum 与 frontend/package-lock.json 应提交到版本库，以便后续严格复现。"

    switch ($Mode) {
        "Dev" {
            Write-Step "启动 Wails 开发环境..."
            $Port = if ($env:WAILS_VITE_PORT) { $env:WAILS_VITE_PORT } else { "8770" }
            Invoke-Checked $GoExe @("run", "github.com/wailsapp/wails/v3/cmd/wails3@v$($Manifest.recommendedVersions.wails)", "dev", "-config", "./build/config.yml", "-port", $Port)
        }
        "Build" {
            Write-Step "构建 Windows 桌面应用..."
            Invoke-Checked $TaskExe @("windows:build")
        }
        "Test" {
            Write-Step "运行 Go 自动化测试..."
            $env:CGO_ENABLED = "0"
            Invoke-Checked $GoExe @("test", "./...")
        }
    }
}
catch {
    Write-Error $_
    exit 1
}
