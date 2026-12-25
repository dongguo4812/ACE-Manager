$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"

$BuildRoot = (Resolve-Path (Join-Path $PSScriptRoot "..\..\build")).Path
$ProjectRoot = Split-Path -Parent $BuildRoot
$Ico = Join-Path $BuildRoot "windows\icon.ico"
$Manifest = Join-Path $BuildRoot "windows\wails.exe.manifest"
$Syso = Join-Path $ProjectRoot "wails_windows_amd64.syso"

function Invoke-Go([string[]]$Arguments) {
    & go @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "Windows resource generation failed (exit code $LASTEXITCODE): go $($Arguments -join ' ')"
    }
}

if (-not (Test-Path -LiteralPath $Ico)) {
    throw "Required Windows icon was not found: $Ico"
}
if (-not (Test-Path -LiteralPath $Manifest)) {
    throw "Required Windows manifest was not found: $Manifest"
}

$Inputs = @($Ico, $Manifest)
$NeedsGeneration = -not (Test-Path -LiteralPath $Syso)
if (-not $NeedsGeneration) {
    $OutputTime = (Get-Item -LiteralPath $Syso).LastWriteTimeUtc
    foreach ($Input in $Inputs) {
        if ((Get-Item -LiteralPath $Input).LastWriteTimeUtc -gt $OutputTime) {
            $NeedsGeneration = $true
            break
        }
    }
}

if (-not $NeedsGeneration) {
    Write-Host "[ACE Manager] Windows icon resource is up to date; generation skipped."
    exit 0
}

$WailsCli = Join-Path $ProjectRoot ".tools\bin\wails3.exe"
if (-not (Test-Path -LiteralPath $WailsCli)) {
    throw "Wails CLI not found: $WailsCli. Run task setup first."
}

Write-Host "[ACE Manager] Generating Windows resources with the installed Wails v3.2.0 CLI..."
Push-Location $BuildRoot
try {
    & $WailsCli generate syso -arch amd64 -icon windows/icon.ico -manifest windows/wails.exe.manifest -out ../wails_windows_amd64.syso
    if ($LASTEXITCODE -ne 0) {
        throw "Windows resource generation failed (exit code $LASTEXITCODE)."
    }
}
finally { Pop-Location }
