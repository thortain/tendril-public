param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril'),
    [string]$HealthUrl = 'http://127.0.0.1:9446/health',
    [string]$PageUrl = 'http://127.0.0.1:9446/',
    [string]$TendrilCli = '',
    [string]$DashboardState = '',
    [int]$DashboardPort = 0,
    [string]$Account = ([Security.Principal.WindowsIdentity]::GetCurrent().Name)
)
$ErrorActionPreference = 'Stop'
throw 'This PowerShell tray installer is superseded. Build tendril-tray with scripts/build-windows.ps1 and use scripts/lab/install-tray.ps1; see docs/PRESENCE.md. Remove any legacy tray task explicitly before enabling native startup.'
# Per-user startup, per the presence contract: the tray runs as the signed-in
# user only, and stopping or removing it never touches services, agents or
# journals.
function Get-TendrilTaskLocalPath([string]$Path) {
    if (-not [IO.Path]::IsPathRooted($Path) -or $Path -notmatch '^[A-Za-z]:[\\/]' -or $Path.Contains('"')) { throw 'An absolute local path without quotes is required' }
    $full = [IO.Path]::GetFullPath($Path).TrimEnd([char[]]'\/')
    if ($full.Length -le 2) { throw 'A drive root is not a task runtime directory' }
    $drive = New-Object IO.DriveInfo([IO.Path]::GetPathRoot($full))
    if ($drive.DriveType -notin @([IO.DriveType]::Fixed, [IO.DriveType]::Removable, [IO.DriveType]::Ram)) { throw 'Task paths must be on a local drive; network and device paths are unsupported' }
    return $full
}
$runtime = Get-TendrilTaskLocalPath $RuntimeRoot
$taskName = 'Tendril Tray'
$sid = (New-Object Security.Principal.NTAccount($Account)).Translate([Security.Principal.SecurityIdentifier]).Value
if ($sid -ne [Security.Principal.WindowsIdentity]::GetCurrent().User.Value -and -not $PSBoundParameters.ContainsKey('RuntimeRoot')) { throw 'Installing for another account requires an explicit RuntimeRoot' }
if (Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue) { throw 'Task already exists; review its current configuration first' }
$script = Join-Path $runtime 'tray\tray-windows.ps1'
if (-not (Test-Path -LiteralPath (Join-Path $runtime 'tray') -PathType Container)) { New-Item -ItemType Directory -Path (Join-Path $runtime 'tray') | Out-Null }
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'tray-windows.ps1') -Destination $script -Force
$arguments = '-NoLogo -NoProfile -NonInteractive -STA -WindowStyle Hidden -ExecutionPolicy Bypass -File "' + $script + '" -RuntimeRoot "' + $runtime + '" -HealthUrl "' + $HealthUrl + '" -PageUrl "' + $PageUrl + '" -DashboardPort ' + $DashboardPort
if ($TendrilCli) { $arguments += ' -TendrilCli "' + (Get-TendrilTaskLocalPath $TendrilCli) + '"' }
if ($DashboardState) { $arguments += ' -DashboardState "' + (Get-TendrilTaskLocalPath $DashboardState) + '"' }
$action = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -Argument $arguments
$principal = New-ScheduledTaskPrincipal -UserId $sid -LogonType Interactive -RunLevel Limited
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $sid
$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName $taskName -Description 'Tendril per-user tray presence for the signed-in desktop' -Action $action -Principal $principal -Trigger $trigger -Settings $settings | Out-Null
$task = Get-ScheduledTask -TaskName $taskName
[pscustomobject]@{ Name=$task.TaskName; State=$task.State.ToString(); Principal=$task.Principal.UserId; LogonType=$task.Principal.LogonType.ToString(); RunLevel=$task.Principal.RunLevel.ToString() } | ConvertTo-Json
