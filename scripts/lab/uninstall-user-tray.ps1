param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril'),
    [string]$Account = ([Security.Principal.WindowsIdentity]::GetCurrent().Name),
    [string]$HealthUrl = 'http://127.0.0.1:9446/health',
    [string]$PageUrl = 'http://127.0.0.1:9446/',
    [int]$DashboardPort = 0,
    [string]$TendrilCli = '',
    [string]$DashboardState = ''
)
$ErrorActionPreference = 'Stop'
# Removal of the retired PowerShell tray task only. Native tray startup is
# managed by tendril-tray -autostart off, using its exact installed arguments.
. (Join-Path $PSScriptRoot 'windows-task-ownership.ps1')
$contract = Get-TendrilTaskContract -Runtime $RuntimeRoot -Kind LegacyTray -HealthUrl $HealthUrl -PageUrl $PageUrl -DashboardPort $DashboardPort -TendrilCli $TendrilCli -DashboardState $DashboardState
$task = Get-ScheduledTask -TaskName $contract.TaskName -TaskPath '\' -ErrorAction SilentlyContinue
if (-not $task) { throw 'Legacy tray task not installed' }
$sid = (New-Object Security.Principal.NTAccount($Account)).Translate([Security.Principal.SecurityIdentifier]).Value
$ownership = Assert-TendrilTaskOwnership -Task $task -AccountSid $sid -Contract $contract
if (-not (Stop-TendrilTaskAndOwners -Ownership $ownership)) { throw 'TASK_RUNNING: legacy tray did not stop; task retained' }
Unregister-ScheduledTask -TaskName $contract.TaskName -TaskPath '\' -Confirm:$false
Write-Output 'legacy tray task removed; native tray, agent and service execution unaffected'
