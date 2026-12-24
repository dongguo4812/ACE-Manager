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
$GoRoot = Join-Path $ToolsRoot ("go-" + $Manifest.tools.go)
$NodeRoot = Join-Path $ToolsRoot ("node-" + $Manifest.tools.node)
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

function Install-Go {
    $GoExe = Join-Path $GoRoot "bin\go.exe"
    if (Test-Path $GoExe) { return }
    Write-Step "下载 Go $($Manifest.tools.go)..."
    New-Item -ItemType Directory -Force -Path $DownloadRoot, $ToolsRoot | Out-Null
    $Archive = Join-Path $DownloadRoot ("go" + $Manifest.tools.go + ".windows-amd64.zip")
    $Url = "https://go.dev/dl/go$($Manifest.tools.go).windows-amd64.zip"
    Invoke-WebRequest -Uri $Url -OutFile $Archive -UseBasicParsing
    $ArchiveHash = (Get-FileHash -LiteralPath $Archive -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($ArchiveHash -ne $Manifest.archives.goWindowsAmd64Sha256) {
        Remove-Item -LiteralPath $Archive -Force
        throw "Go 安装包 SHA-256 校验失败，已拒绝解压。"
    }
    $TempRoot = Join-Path $ToolsRoot "go-extract"
    if (Test-Path $TempRoot) { Remove-Item -LiteralPath $TempRoot -Recurse -Force }
    Expand-Archive -LiteralPath $Archive -DestinationPath $TempRoot -Force
    $ExtractedGo = Join-Path $TempRoot "go"
    if (-not (Test-Path (Join-Path $ExtractedGo "bin\\go.exe"))) { throw "Go 安装包解压后未找到 go.exe。" }
    if (Test-Path $GoRoot) { Remove-Item -LiteralPath $GoRoot -Recurse -Force }
    Move-Item -LiteralPath $ExtractedGo -Destination $GoRoot
    Remove-Item -LiteralPath $TempRoot -Recurse -Force
    if (-not (Test-Path $GoExe)) { throw "Go 安装包安装后未找到 go.exe。" }
}

function Install-Node {
    $NodeExe = Join-Path $NodeRoot "node.exe"
    if (Test-Path $NodeExe) { return }
    Write-Step "下载 Node.js $($Manifest.tools.node)（内含 npm）..."
    New-Item -ItemType Directory -Force -Path $DownloadRoot | Out-Null
    $Archive = Join-Path $DownloadRoot ("node-v" + $Manifest.tools.node + "-win-x64.zip")
    $TempRoot = Join-Path $ToolsRoot "node-extract"
    $Url = "https://nodejs.org/dist/v$($Manifest.tools.node)/node-v$($Manifest.tools.node)-win-x64.zip"
    Invoke-WebRequest -Uri $Url -OutFile $Archive -UseBasicParsing
    $ArchiveHash = (Get-FileHash -LiteralPath $Archive -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($ArchiveHash -ne $Manifest.archives.nodeWindowsX64Sha256) {
        Remove-Item -LiteralPath $Archive -Force
        throw "Node.js 安装包 SHA-256 校验失败，已拒绝解压。"
    }
    if (Test-Path $TempRoot) { Remove-Item -LiteralPath $TempRoot -Recurse -Force }
    Expand-Archive -LiteralPath $Archive -DestinationPath $TempRoot -Force
    $Extracted = Join-Path $TempRoot ("node-v" + $Manifest.tools.node + "-win-x64")
    New-Item -ItemType Directory -Force -Path $NodeRoot | Out-Null
    Copy-Item -Path (Join-Path $Extracted "*") -Destination $NodeRoot -Recurse -Force
    Remove-Item -LiteralPath $TempRoot -Recurse -Force
    if (-not (Test-Path $NodeExe)) { throw "Node.js 安装包解压后未找到 node.exe。" }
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

    if ($Mode -ne "Doctor") {
        New-Item -ItemType Directory -Force -Path $ToolsRoot, $BinRoot, $DownloadRoot | Out-Null
        Install-Go
        Install-Node
    }
    else {
        if (-not (Test-Path (Join-Path $GoRoot "bin\go.exe"))) { throw "项目内 Go 尚未安装，请先运行 task setup。" }
        if (-not (Test-Path (Join-Path $NodeRoot "node.exe"))) { throw "项目内 Node.js 尚未安装，请先运行 task setup。" }
    }

    $env:PATH = (Join-Path $GoRoot "bin") + ";" + $NodeRoot + ";" + $BinRoot + ";" + $env:PATH
    $env:GOROOT = $GoRoot
    $env:GOPATH = Join-Path $ToolsRoot "gopath"
    $env:GOCACHE = Join-Path $ToolsRoot "gocache"
    $env:GOBIN = $BinRoot
    $env:npm_config_cache = Join-Path $ToolsRoot "npm-cache"
    New-Item -ItemType Directory -Force -Path $env:GOPATH, $env:GOCACHE, $env:npm_config_cache | Out-Null

    $GoVersion = (& (Join-Path $GoRoot "bin\go.exe") version).Trim()
    if ($GoVersion -ne "go version go$($Manifest.tools.go) windows/amd64") {
        throw "Go 版本不匹配：$GoVersion；要求 go$($Manifest.tools.go)。"
    }
    $NodeVersion = (& (Join-Path $NodeRoot "node.exe") --version).Trim().TrimStart([char]"v")
    if ($NodeVersion -ne $Manifest.tools.node) { throw "Node.js 版本不匹配：$NodeVersion；要求 $($Manifest.tools.node)。" }
    $NpmVersion = (& (Join-Path $NodeRoot "npm.cmd") --version).Trim()
    if ($NpmVersion -ne $Manifest.tools.npm) { throw "npm 版本不匹配：$NpmVersion；要求 $($Manifest.tools.npm)。" }

    if ($Mode -eq "Doctor") {
        Write-Step "Go $GoVersion；Node.js v$NodeVersion；npm $NpmVersion"
        if (-not (Test-Path (Join-Path $Root "go.sum"))) { throw "go.sum 不存在；请运行 task setup 生成并锁定 Go 依赖。" }
        if (-not (Test-Path (Join-Path $Root "frontend\package-lock.json"))) { throw "前端 package-lock.json 不存在；请运行 task setup 生成依赖锁文件。" }
        Invoke-Checked (Join-Path $GoRoot "bin\go.exe") @("mod", "verify")
        Invoke-Checked (Join-Path $NodeRoot "npm.cmd") @("ls", "--depth=0") (Join-Path $Root "frontend")
        Write-Step "环境检查通过。"
        exit 0
    }

    Write-Step "整理并下载 Go 模块依赖..."
    $GoExe = Join-Path $GoRoot "bin\go.exe"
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
            & (Join-Path $NodeRoot "npm.cmd") ls --depth=0 --no-audit
            $InstallFrontend = ($LASTEXITCODE -ne 0)
        }
    }

    if ($InstallFrontend -and (Test-Path $LockFile)) {
        Write-Step "按 package-lock.json 安装/修复前端依赖..."
        try {
            Invoke-Checked (Join-Path $NodeRoot "npm.cmd") @("ci", "--no-audit", "--no-fund") $FrontendRoot
        }
        catch {
            Write-Step "依赖锁文件与 package.json 不一致，重新生成锁文件并安装..."
            Invoke-Checked (Join-Path $NodeRoot "npm.cmd") @("install", "--no-audit", "--no-fund") $FrontendRoot
        }
    }
    elseif ($InstallFrontend) {
        Write-Step "首次安装前端依赖并生成 package-lock.json..."
        Invoke-Checked (Join-Path $NodeRoot "npm.cmd") @("install", "--no-audit", "--no-fund") $FrontendRoot
    }
    else {
        Write-Step "前端依赖与锁文件一致，跳过重复安装。"
    }

    Write-Step "安装固定版本的 Task 工具..."
    Invoke-Checked (Join-Path $GoRoot "bin\go.exe") @("install", "github.com/go-task/task/v3/cmd/task@v$($Manifest.tools.task)")

    Write-Step "生成 Wails 3.2.0 前端绑定..."
    Invoke-Checked (Join-Path $GoRoot "bin\go.exe") @("run", "github.com/wailsapp/wails/v3/cmd/wails3@v$($Manifest.tools.wails)", "generate", "bindings", "-ts", "-clean=true")

    Write-Step "初始化完成。Go、Node.js、npm、Task 与缓存均位于项目 .tools 目录；未修改系统 PATH 或全局安装。"
    Write-Step "首次初始化生成的 go.sum 与 frontend/package-lock.json 应提交到版本库，以便后续严格复现。"

    switch ($Mode) {
        "Dev" {
            Write-Step "启动 Wails 开发环境..."
            $Port = if ($env:WAILS_VITE_PORT) { $env:WAILS_VITE_PORT } else { "9245" }
            Invoke-Checked (Join-Path $GoRoot "bin\go.exe") @("run", "github.com/wailsapp/wails/v3/cmd/wails3@v$($Manifest.tools.wails)", "dev", "-config", "./build/config.yml", "-port", $Port)
        }
        "Build" {
            Write-Step "构建 Windows 桌面应用..."
            Invoke-Checked (Join-Path $BinRoot "task.exe") @("windows:build")
        }
        "Test" {
            Write-Step "运行 Go 自动化测试..."
            $env:CGO_ENABLED = "0"
            Invoke-Checked (Join-Path $GoRoot "bin\go.exe") @("test", "./...")
        }
    }
}
catch {
    Write-Error $_
    exit 1
}
