$ErrorActionPreference = 'Stop'
$targets = @(
 @{Name='RiotClientServices.exe'; Role='candidate'},
 @{Name='LeagueClient.exe'; Role='candidate'},
 @{Name='SGuard64.exe'; Role='ace-reference'},
 @{Name='SGuardSvc64.exe'; Role='ace-reference'}
)
$sourceIds = @()
try {
 foreach ($target in $targets) {
  $id = "ACEManager-" + [guid]::NewGuid().ToString('N')
  $query = "SELECT * FROM Win32_ProcessStartTrace WHERE ProcessName = '$($target.Name)'"
  Register-WmiEvent -Query $query -SourceIdentifier $id -MessageData $target.Role | Out-Null
  $sourceIds += $id
 }
 while ($true) {
  $event = Wait-Event -Timeout 1
  if ($null -eq $event) { continue }
  try {
   $newEvent = $event.SourceEventArgs.NewEvent
   $processId = [uint32]$newEvent.ProcessID
   $name = [string]$newEvent.ProcessName
   $parent = [uint32]$newEvent.ParentProcessID
   $session = [uint32]$newEvent.SessionID
   $path = $null
   for ($i = 0; $i -lt 5 -and -not $path; $i++) {
    $proc = Get-CimInstance Win32_Process -Filter "ProcessId = $processId" -ErrorAction SilentlyContinue
    if ($proc) { $path = $proc.ExecutablePath; break }
    Start-Sleep -Milliseconds 100
   }
   $role = 'candidate'
   if ($name -in @('SGuard64.exe','SGuardSvc64.exe')) { $role = 'ace-reference' }
   [pscustomobject]@{processName=$name; processId=$processId; parentProcessId=$parent; sessionId=$session; executablePath=$path; role=$role; observedAt=[DateTime]::UtcNow.ToString('o')} | ConvertTo-Json -Compress
  } finally {
   Remove-Event -EventIdentifier $event.EventIdentifier -ErrorAction SilentlyContinue
  }
 }
} finally {
 foreach ($id in $sourceIds) {
  Unregister-Event -SourceIdentifier $id -ErrorAction SilentlyContinue
  Get-Event -SourceIdentifier $id -ErrorAction SilentlyContinue | Remove-Event -ErrorAction SilentlyContinue
 }
}
