param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril'),
    [string]$ConfigPath = '',
    [string]$Account = ([Security.Principal.WindowsIdentity]::GetCurrent().Name)
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
. (Join-Path $PSScriptRoot 'windows-background-common.ps1')

function Get-TendrilTaskLocalPath([string]$Path) {
    if (-not [IO.Path]::IsPathRooted($Path) -or $Path -notmatch '^[A-Za-z]:[\\/]' -or $Path.Contains('"')) { throw 'An absolute local path without quotes is required' }
    $full = [IO.Path]::GetFullPath($Path).TrimEnd([char[]]'\/')
    if ($full.Length -le 2) { throw 'A drive root is not a task runtime directory' }
    $drive = New-Object IO.DriveInfo([IO.Path]::GetPathRoot($full))
    if ($drive.DriveType -notin @([IO.DriveType]::Fixed, [IO.DriveType]::Removable, [IO.DriveType]::Ram)) { throw 'Task paths must be on a local drive; network and device paths are unsupported' }
    return $full
}

# The signed-in-session companion runs as the SELECTED user, in that user's
# interactive session, from that user's own protected runtime. Session
# selection is explicit (account SID + at-logon trigger); nothing about the
# service identity or console state is inferred.
$runtime = Get-TendrilTaskLocalPath $RuntimeRoot
if (-not $ConfigPath) { $ConfigPath = Join-Path $runtime 'user\endpoint.json' }
$ConfigPath = Get-TendrilTaskLocalPath $ConfigPath
$taskName = 'Tendril User Endpoint'
$sid = (New-Object Security.Principal.NTAccount($Account)).Translate([Security.Principal.SecurityIdentifier]).Value
if ($sid -ne [Security.Principal.WindowsIdentity]::GetCurrent().User.Value -and -not $PSBoundParameters.ContainsKey('RuntimeRoot')) { throw 'Installing for another account requires an explicit RuntimeRoot' }
foreach ($value in @($runtime,$ConfigPath)) { if ($value.Contains('"')) { throw 'Quotes are not supported in installation paths' } }
$binary = Join-Path $runtime 'bin\tendril-endpoint.exe'
Assert-TendrilGuiExecutable $binary
if (-not (Test-Path -LiteralPath $ConfigPath -PathType Leaf)) { throw 'Companion endpoint configuration is missing; enroll the user-session route first (same device_id, route user)' }
foreach ($path in @($runtime,(Split-Path -Parent $binary),$binary,(Split-Path -Parent $ConfigPath),$ConfigPath)) {
    if ((Get-Item -LiteralPath $path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Reparse-point runtime paths are not supported' }
    foreach ($rule in (Get-Acl -LiteralPath $path).Access) {
        if ($rule.AccessControlType -eq 'Allow' -and $rule.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value -notin @($sid,'S-1-5-18','S-1-5-32-544')) { throw 'Runtime ACL permits an unexpected account' }
    }
}
if (Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue) { throw 'Task already exists; review its current configuration first' }
$action = New-ScheduledTaskAction -Execute $binary -Argument ('-config "' + $ConfigPath + '"') -WorkingDirectory (Split-Path -Parent $ConfigPath)
$principal = New-ScheduledTaskPrincipal -UserId $sid -LogonType Interactive -RunLevel Limited
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $sid
$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 3 -RestartInterval ([TimeSpan]::FromMinutes(1)) -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName $taskName -Description 'Tendril signed-in-session companion endpoint for the selected account' -Action $action -Principal $principal -Trigger $trigger -Settings $settings | Out-Null
# Registration does not start another runner in the already active session.
$task = Get-ScheduledTask -TaskName $taskName
[pscustomobject]@{ Name=$task.TaskName; State=$task.State.ToString(); Principal=$task.Principal.UserId; LogonType=$task.Principal.LogonType.ToString(); RunLevel=$task.Principal.RunLevel.ToString(); Action=$task.Actions.Arguments; RestartCount=$task.Settings.RestartCount } | ConvertTo-Json
