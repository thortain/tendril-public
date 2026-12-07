$ErrorActionPreference = 'Stop'
# Remove the snapshot task and its staged wrapper. Snapshot files are
# operator data: retained on disk and removed explicitly, never here.
if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'Run service helpers from an elevated PowerShell session' }
$task = Get-ScheduledTask -TaskName 'Tendril Host Backup' -ErrorAction SilentlyContinue
if (-not $task) { throw 'Task not installed' }
Unregister-ScheduledTask -TaskName 'Tendril Host Backup' -Confirm:$false
$wrapper = Join-Path (Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Tendril') 'host\run-backup.ps1'
if (Test-Path -LiteralPath $wrapper) { Remove-Item -LiteralPath $wrapper -Force }
Write-Output 'snapshot task removed; snapshot files retained'
