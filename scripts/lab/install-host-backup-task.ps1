param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Tendril'),
    [string]$ConfigPath = '',
    [string]$SnapshotRoot = '',
    [int]$Keep = 7,
    [string]$AtTime = '02:30'
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'windows-service-common.ps1')
# Register the daily broker-snapshot task under the same protected runtime
# the host service uses. The task runs as SYSTEM, which the runtime ACLs
# already admit; snapshot files inherit the protected directory.
$elevated = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $elevated) { throw 'Run service helpers from an elevated PowerShell session' }
$RuntimeRoot = Get-TendrilLocalPath $RuntimeRoot
if (-not $ConfigPath) { $ConfigPath = Join-Path $RuntimeRoot 'host\host.json' }
if (-not $SnapshotRoot) { $SnapshotRoot = Join-Path $RuntimeRoot 'host\snapshots' }
$ConfigPath = Get-TendrilLocalPath $ConfigPath
$SnapshotRoot = Get-TendrilLocalPath $SnapshotRoot
if ($RuntimeRoot -ieq $SnapshotRoot -or $RuntimeRoot.StartsWith($SnapshotRoot + '\', [StringComparison]::OrdinalIgnoreCase)) { throw 'Select a dedicated snapshot directory, not the runtime or its parent' }
if ($Keep -lt 1) { throw 'Keep must be at least 1' }
if ($AtTime -notmatch '^\d{2}:\d{2}$') { throw 'AtTime must be HH:MM' }
if (-not (Test-Path -LiteralPath (Join-Path $RuntimeRoot 'bin\tendril-host.exe') -PathType Leaf)) { throw 'Stage bin/tendril-host.exe first' }
if (-not (Test-Path -LiteralPath $ConfigPath -PathType Leaf)) { throw "host configuration missing: $ConfigPath" }
$taskName = 'Tendril Host Backup'
if (Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue) { throw 'Task already exists; review its current configuration first' }
if (Test-Path -LiteralPath $SnapshotRoot) {
    if (Get-ChildItem -LiteralPath $SnapshotRoot -Force | Where-Object { $_.PSIsContainer -or $_.Name -notlike 'tendril-*.tar.gz' }) { throw 'SnapshotRoot must be a dedicated snapshot directory' }
}
New-Item -ItemType Directory -Path $SnapshotRoot -Force | Out-Null
Set-TendrilDirectoryAcl $SnapshotRoot
$wrapper = Join-Path $RuntimeRoot 'host\run-backup.ps1'
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'backup-host.ps1') -Destination $wrapper -Force
$action = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -Argument ('-NoLogo -NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -File "' + $wrapper + '" -RuntimeRoot "' + $RuntimeRoot + '" -ConfigPath "' + $ConfigPath + '" -SnapshotRoot "' + $SnapshotRoot + '" -Keep ' + $Keep)
$principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Limited
$trigger = New-ScheduledTaskTrigger -Daily -At $AtTime
$settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -ExecutionTimeLimit ([TimeSpan]::FromMinutes(30)) -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName $taskName -Description 'Daily Tendril broker snapshot with retention' -Action $action -Principal $principal -Trigger $trigger -Settings $settings | Out-Null
$task = Get-ScheduledTask -TaskName $taskName
[pscustomobject]@{ Name=$task.TaskName; State=$task.State.ToString(); Principal=$task.Principal.UserId; Trigger=($task.Triggers | ForEach-Object { $_.StartBoundary }); Keep=$Keep } | ConvertTo-Json
