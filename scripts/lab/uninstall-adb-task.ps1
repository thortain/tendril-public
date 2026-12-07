param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril'),
    [string]$ConfigPath = '',
    [string]$Account = ([Security.Principal.WindowsIdentity]::GetCurrent().Name),
    [switch]$RemoveState
)
$ErrorActionPreference = 'Stop'
# A same-named task is only touched when its root scope, bound account and
# this runtime's script action (direct or recognized legacy form) all verify.
# State removal waits for the verified runtime's processes to exit, so it
# never races a live endpoint holding files.
. (Join-Path $PSScriptRoot 'windows-task-ownership.ps1')

function Get-TendrilTaskLocalPath([string]$Path) {
    if (-not [IO.Path]::IsPathRooted($Path) -or $Path -notmatch '^[A-Za-z]:[\\/]' -or $Path.Contains('"')) { throw 'An absolute local path without quotes is required' }
    $full = [IO.Path]::GetFullPath($Path).TrimEnd([char[]]'\/')
    if ($full.Length -le 2) { throw 'A drive root is not a task runtime directory' }
    return $full
}

$taskName = 'Tendril ADB Bridge'
$runtime = Get-TendrilTaskLocalPath $RuntimeRoot
$bridge = Get-TendrilTaskLocalPath (Join-Path $runtime 'adbbridge')
$removed = @()
$contract = Get-TendrilTaskContract -Runtime $runtime -ConfigPath $ConfigPath -Kind ADB
$task = Get-ScheduledTask -TaskName $taskName -TaskPath '\' -ErrorAction SilentlyContinue
if ($task) {
    $sid = (New-Object Security.Principal.NTAccount($Account)).Translate([Security.Principal.SecurityIdentifier]).Value
    $ownership = Assert-TendrilTaskOwnership -Task $task -AccountSid $sid -Contract $contract
    if (-not (Stop-TendrilTaskAndOwners -Ownership $ownership)) {
        throw 'TASK_RUNNING: the bridge process owned by this runtime did not exit after stopping the task; the task was stopped but left installed, and no state was removed'
    }
    Unregister-ScheduledTask -TaskName $taskName -TaskPath '\' -Confirm:$false
    $removed += "task:$taskName"
}
$kept = @()
if ($RemoveState) {
    if (@(Get-TendrilTaskOwnerProcesses -Contract $contract).Count) { throw 'TASK_RUNNING: a matching bridge process is still running; state retained' }
    if ([IO.Path]::GetDirectoryName($bridge) -ine $runtime) { throw 'Refusing state removal outside the selected runtime' }
    if ((Test-Path -LiteralPath $bridge) -and ((Get-Item -LiteralPath $bridge).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Refusing state removal through a reparse point' }
    if (Test-Path -LiteralPath $bridge) { Remove-Item -LiteralPath $bridge -Recurse -Force; $removed += "path:$bridge" }
} else {
    if (Test-Path -LiteralPath $bridge) { $kept += $bridge }
    if ($kept.Count -gt 0) { Write-Warning 'ADB bridge configuration and runtime retained; they hold the client API token. Remove manually or re-run with -RemoveState after review.' }
}
[pscustomobject]@{ Removed = $removed; Retained = $kept; RemoveState = [bool]$RemoveState } | ConvertTo-Json
