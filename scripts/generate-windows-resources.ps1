$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"

$BuildRoot = (Resolve-Path (Join-Path $PSScriptRoot "..\build")).Path
$ProjectRoot = Split-Path -Parent $BuildRoot
$AppIcon = Join-Path $BuildRoot "appicon.png"
$Ico = Join-Path $BuildRoot "windows\icon.ico"
$Manifest = Join-Path $BuildRoot "windows\wails.exe.manifest"
$Syso = Join-Path $ProjectRoot "wails_windows_amd64.syso"

function Invoke-Go([string[]]$Arguments) {
    & go @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "Windows 资源生成失败（退出码 $LASTEXITCODE）：go $($Arguments -join ' ')"
    }
}

if (-not (Test-Path -LiteralPath $AppIcon)) {
    Write-Host "[ACE Manager] 首次生成应用图标源文件..."
    Push-Location $BuildRoot
    try {
        Invoke-Go @("run", "github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0", "generate", "icons", "-example")
    }
    finally { Pop-Location }
}

$Inputs = @($AppIcon, $Manifest)
$Outputs = @($Ico, $Syso)
$NeedsGeneration = $false
foreach ($Output in $Outputs) {
    if (-not (Test-Path -LiteralPath $Output)) {
        $NeedsGeneration = $true
        break
    }
    $OutputTime = (Get-Item -LiteralPath $Output).LastWriteTimeUtc
    foreach ($Input in $Inputs) {
        if ((Get-Item -LiteralPath $Input).LastWriteTimeUtc -gt $OutputTime) {
            $NeedsGeneration = $true
            break
        }
    }
    if ($NeedsGeneration) { break }
}

if (-not $NeedsGeneration) {
    Write-Host "[ACE Manager] Windows ICO 和 syso 均为最新，跳过生成。"
    exit 0
}

Write-Host "[ACE Manager] 图标或 manifest 已变化，更新 ICO 和 syso..."
Push-Location $BuildRoot
try {
    Invoke-Go @("run", "github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0", "generate", "icons", "-input", "appicon.png", "-windowsfilename", "windows/icon.ico", "-macfilename", "")
    Invoke-Go @("run", "github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0", "generate", "syso", "-arch", "amd64", "-icon", "windows/icon.ico", "-manifest", "windows/wails.exe.manifest", "-out", "../wails_windows_amd64.syso")
}
finally { Pop-Location }
