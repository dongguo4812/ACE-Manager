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
        throw "Windows resource generation failed (exit code $LASTEXITCODE): go $($Arguments -join ' ')"
    }
}

if (-not (Test-Path -LiteralPath $AppIcon)) {
    Write-Host "[ACE Manager] Creating the initial application icon source..."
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
    Write-Host "[ACE Manager] Windows ICO and syso are up to date; generation skipped."
    exit 0
}

Write-Host "[ACE Manager] Icon or manifest changed; regenerating ICO and syso..."
Push-Location $BuildRoot
try {
    New-Item -ItemType Directory -Force -Path "darwin" | Out-Null
    Invoke-Go @("run", "github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0", "generate", "icons", "-input", "appicon.png", "-windowsfilename", "windows/icon.ico", "-macfilename=darwin/icons.icns")
    Invoke-Go @("run", "github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0", "generate", "syso", "-arch", "amd64", "-icon", "windows/icon.ico", "-manifest", "windows/wails.exe.manifest", "-out", "../wails_windows_amd64.syso")
}
finally { Pop-Location }
