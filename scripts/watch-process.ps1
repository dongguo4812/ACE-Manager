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
  Register-WmiEvent -Query $query -SourceIdentifier $id | Out-Null
  $sourceIds += $id
 }

 # Emit a baseline snapshot so an already-running ACE process is not mistaken
 # for a missing process-start event.
 $names = @($targets | ForEach-Object { $_.Name })
 Get-CimInstance Win32_Process -ErrorAction SilentlyContinue |
  Where-Object { $names -contains $_.Name } |
  ForEach-Object {
   $role = 'candidate'
   if ($_.Name -in @('SGuard64.exe','SGuardSvc64.exe')) { $role = 'ace-reference' }
   [pscustomobject]@{
    eventType='baseline'; role=$role; processName=$_.Name; processId=[uint32]$_.ProcessId
    parentProcessId=[uint32]$_.ParentProcessId; sessionId=0
    executablePath=$_.ExecutablePath; observedAt=[DateTime]::UtcNow.ToString('o')
   } | ConvertTo-Json -Compress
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
   [pscustomobject]@{
    eventType='start'; role=$role; processName=$name; processId=$processId
    parentProcessId=$parent; sessionId=$session; executablePath=$path
    observedAt=[DateTime]::UtcNow.ToString('o')
   } | ConvertTo-Json -Compress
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
