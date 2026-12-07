param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril'),
    [string]$ConfigPath = '',
    [string]$Account = ([Security.Principal.WindowsIdentity]::GetCurrent().Name)
)
$ErrorActionPreference = 'Stop'
# Removes the companion task and its staged wrapper. The companion's enrollment,
# keys and state are operator data under the user's runtime: revoke the route
# and delete state explicitly, never here. A task is only touched when its
# root scope, bound account and this runtime's script action all verify; a
# same-named task with another runtime, account or action is refused without
# modification.
. (Join-Path $PSScriptRoot 'windows-task-ownership.ps1')
function Get-TendrilTaskLocalPath([string]$Path) {
    if (-not [IO.Path]::IsPathRooted($Path) -or $Path -notmatch '^[A-Za-z]:[\\/]' -or $Path.Contains('"')) { throw 'An absolute local path without quotes is required' }
    $full = [IO.Path]::GetFullPath($Path).TrimEnd([char[]]'\/')
    if ($full.Length -le 2) { throw 'A drive root is not a task runtime directory' }
    $drive = New-Object IO.DriveInfo([IO.Path]::GetPathRoot($full))
    if ($drive.DriveType -notin @([IO.DriveType]::Fixed, [IO.DriveType]::Removable, [IO.DriveType]::Ram)) { throw 'Task paths must be on a local drive; network and device paths are unsupported' }
    return $full
}
$taskName = 'Tendril User Endpoint'
$runtime = Get-TendrilTaskLocalPath $RuntimeRoot
$task = Get-ScheduledTask -TaskName $taskName -TaskPath '\' -ErrorAction SilentlyContinue
if (-not $task) { throw 'Task not installed' }
$sid = (New-Object Security.Principal.NTAccount($Account)).Translate([Security.Principal.SecurityIdentifier]).Value
$ownership = Assert-TendrilTaskOwnership -Task $task -Runtime $runtime -AccountSid $sid -ConfigPath $ConfigPath
if (-not (Stop-TendrilTaskAndOwners -Ownership $ownership)) {
    throw 'TASK_RUNNING: the endpoint process owned by this runtime did not exit after stopping the task; the task was stopped but left installed for investigation'
}
Unregister-ScheduledTask -TaskName $taskName -TaskPath '\' -Confirm:$false
$wrapper = Join-Path $runtime 'user\run.ps1'
if (Test-Path -LiteralPath $wrapper) { Remove-Item -LiteralPath $wrapper -Force }
Write-Output 'companion task removed; enrollment and state retained (revoke the route explicitly)'
