[CmdletBinding()]
param(
    [ValidateSet("Setup", "Build", "Test")]
    [string]$Mode = "Setup"
)

$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$Root = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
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

function Refresh-ProcessPath {
    $MachinePath = [Environment]::GetEnvironmentVariable("Path", "Machine")
    $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
    $env:PATH = (@($MachinePath, $UserPath, $env:PATH) -join ";")
    $env:PATH = (($env:PATH -split ";" | Where-Object { $_ } | Select-Object -Unique) -join ";")
}

function Ensure-SystemPrerequisites {
    Refresh-ProcessPath

    $Missing = @()
    if (-not (Get-Command "go.exe" -ErrorAction SilentlyContinue) -and
        -not (Get-Command "go" -ErrorAction SilentlyContinue)) {
        $Missing += @{ Id = "GoLang.Go"; Name = "Go" }
    }
    if (-not (Get-Command "node.exe" -ErrorAction SilentlyContinue) -and
        -not (Get-Command "node" -ErrorAction SilentlyContinue)) {
        $Missing += @{ Id = "OpenJS.NodeJS.LTS"; Name = "Node.js LTS" }
    }

    if ($Missing.Count -eq 0) {
        Write-Step "检测到 Go 和 Node.js，跳过系统环境安装。"
        return
    }

    $Winget = Get-Command "winget.exe" -ErrorAction SilentlyContinue
    if (-not $Winget) { $Winget = Get-Command "winget" -ErrorAction SilentlyContinue }
    if (-not $Winget) {
        throw "缺少 Go/Node.js，且系统未找到 winget。请先安装 Windows 应用安装程序（App Installer），再重新双击本脚本。"
    }

    foreach ($Item in $Missing) {
        Write-Step "正在通过 winget 安装缺失组件：$($Item.Name)"
        & $Winget.Source install --id $Item.Id --exact --silent --accept-package-agreements --accept-source-agreements
        if ($LASTEXITCODE -ne 0) {
            throw "安装 $($Item.Name) 失败（退出码 $LASTEXITCODE）。请检查网络或 winget 源后重试。"
        }
    }

    Refresh-ProcessPath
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
    Ensure-SystemPrerequisites
    Resolve-SystemToolchain

    $env:PATH = $BinRoot + ";" + $env:PATH
    $env:GOBIN = $BinRoot

    # setup/doctor/build/test 是显式环境管理入口；日常 task dev 不调用本脚本。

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
            # npm ls 的退出码在空 node_modules 等异常状态下不足以单独证明依赖完整。
            # 同时核对 package.json 声明的所有顶层依赖确实存在于 npm ls 结果中。
            $PackageManifest = Get-Content -LiteralPath (Join-Path $FrontendRoot "package.json") -Raw -Encoding UTF8 | ConvertFrom-Json
            $ExpectedPackages = @()
            foreach ($SectionName in @("dependencies", "devDependencies")) {
                $DeclaredPackages = $PackageManifest.$SectionName
                if ($null -ne $DeclaredPackages) {
                    foreach ($DeclaredPackage in $DeclaredPackages.PSObject.Properties) {
                        $ExpectedPackages += $DeclaredPackage.Name
                    }
                }
            }

            $NpmListOutput = (& $NpmCmd ls --depth=0 --json --no-audit 2>$null | Out-String)
            $NpmListExitCode = $LASTEXITCODE
            $NpmListJson = $null
            if ($NpmListExitCode -eq 0 -and -not [string]::IsNullOrWhiteSpace($NpmListOutput)) {
                try { $NpmListJson = $NpmListOutput | ConvertFrom-Json -ErrorAction Stop }
                catch { $NpmListJson = $null }
            }

            $DependenciesComplete = ($null -ne $NpmListJson -and $null -ne $NpmListJson.dependencies)
            if ($DependenciesComplete) {
                foreach ($PackageName in $ExpectedPackages) {
                    $InstalledPackage = $NpmListJson.dependencies.PSObject.Properties |
                        Where-Object { $_.Name -eq $PackageName } |
                        Select-Object -First 1
                    if ($null -eq $InstalledPackage -or
                        [string]::IsNullOrWhiteSpace([string]$InstalledPackage.Value.version) -or
                        $InstalledPackage.Value.missing -or
                        $InstalledPackage.Value.invalid) {
                        $DependenciesComplete = $false
                        break
                    }
                }
            }
            $InstallFrontend = -not $DependenciesComplete
            if ($InstallFrontend) {
                Write-Step "检测到前端依赖缺失或不完整（npm ls 退出码：$NpmListExitCode），将重新安装。"
            }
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

    $WailsVersion = $Manifest.recommendedVersions.wails
    $GoModuleCache = (& $GoExe env GOMODCACHE).Trim()
    $WailsCli = Join-Path $BinRoot "wails3.exe"
    Write-Step "安装/更新 Wails $WailsVersion CLI 到项目 .tools\\bin..."
    Write-Step "Go 模块缓存：$GoModuleCache"
    # Wails v3.2.0 在部分 GOPROXY 镜像上元数据请求会长时间等待后返回 404。
    # 安装 CLI 时直接走模块声明的 VCS 源，避免在不可用的代理端点反复等待。
    $PreviousWailsGoProxy = $env:GOPROXY
    try {
        $env:GOPROXY = "direct"
        Write-Step "Wails CLI 使用 GOPROXY=direct 获取模块；正在输出 Go 下载/编译详情..."
        Invoke-Checked $GoExe @("install", "-x", "github.com/wailsapp/wails/v3/cmd/wails3@v$WailsVersion")
    }
    finally {
        if ($null -eq $PreviousWailsGoProxy) { Remove-Item Env:GOPROXY -ErrorAction SilentlyContinue }
        else { $env:GOPROXY = $PreviousWailsGoProxy }
    }
    if (-not (Test-Path -LiteralPath $WailsCli)) {
        throw "Wails CLI 安装后仍未找到：$WailsCli"
    }
    Write-Step "使用已安装的 Wails CLI 生成前端绑定..."
    Invoke-Checked $WailsCli @("generate", "bindings", "-ts", "-clean=true")

    Write-Step "初始化完成。Go、Node.js、npm 复用系统已有安装；仅 Task（系统缺少时）和缓存使用 .tools 目录。"
    Write-Step "首次初始化生成的 go.sum 与 frontend/package-lock.json 应提交到版本库，以便后续严格复现。"

}
catch {
    Write-Error $_
    exit 1
}
