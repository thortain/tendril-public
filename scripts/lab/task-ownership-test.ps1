# Contract-level checks. Actual Task Scheduler acceptance is a separate drill.
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'windows-task-ownership.ps1')
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$runtime = 'C:\Tendril Task Fixture'
$contract = Get-TendrilTaskContract -Runtime $runtime
function New-TaskFixture([switch]$Legacy) {
    $action = if ($Legacy) { @{ Execute=$contract.LegacyExecutable; Arguments=$contract.LegacyArguments; WorkingDirectory='' } } else { @{ Execute=$contract.Binary; Arguments=$contract.DirectArguments; WorkingDirectory=$contract.WorkingDirectory } }
    [pscustomobject]@{ TaskName='Tendril User Endpoint'; TaskPath='\'; Principal=[pscustomobject]@{UserId=$sid;LogonType='Interactive';RunLevel='Limited'}; Actions=@([pscustomobject]$action) }
}
function Accepted($task) { Assert-TendrilTaskOwnership -Task $task -Contract $contract -AccountSid $sid | Out-Null }
function Refused([string]$Label, $task) {
    $denied=$false
    try { Accepted $task } catch { $denied=$true }
    if (-not $denied) { throw ('Accepted a foreign task: ' + $Label) }
}
Accepted (New-TaskFixture)
Accepted (New-TaskFixture -Legacy)
$t=New-TaskFixture; $t.Principal.UserId='S-1-5-21-1-2-3-9999'; Refused 'foreign account' $t
$t=New-TaskFixture; $t.Principal.RunLevel='Highest'; Refused 'elevated context' $t
$t=New-TaskFixture; $t.TaskPath='\Other\'; Refused 'other folder' $t
$t=New-TaskFixture; $t.Actions[0].Arguments += ' -version'; Refused 'extra action argument' $t
$t=New-TaskFixture; $t.Actions[0].Arguments=$contract.DirectArguments.Replace('endpoint.json','endpoint.json.other'); Refused 'other config' $t
$t=New-TaskFixture; $t.Actions[0].WorkingDirectory='C:\Other'; Refused 'other working directory' $t
$t=New-TaskFixture; $t.Actions += $t.Actions[0]; Refused 'additional action' $t
$t=New-TaskFixture -Legacy; $t.Actions[0].Arguments=$contract.LegacyArguments.Replace('user\run.ps1','other\run.ps1'); Refused 'another script under the same runtime' $t
$t=New-TaskFixture -Legacy; $t.Actions[0].Arguments='-File "C:\Tendril Task Fixture\user\run.ps1"'; Refused 'unsupported abbreviated wrapper' $t
$t=New-TaskFixture; $t.Principal.UserId=[Security.Principal.WindowsIdentity]::GetCurrent().Name; Accepted $t
Write-Output 'Generated direct and legacy tasks accepted; foreign account, action, folder, working directory and extra arguments refused.'
