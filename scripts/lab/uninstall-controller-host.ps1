param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Tendril'),
    [switch]$RemoveState,
    [string]$ExpectedComputerName = ''
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'windows-service-common.ps1')
Assert-TendrilAdministrator
if ($ExpectedComputerName -and $env:COMPUTERNAME -ine $ExpectedComputerName) { throw 'Unexpected target computer' }
$root = Get-TendrilLocalPath $RuntimeRoot
$state = Get-TendrilLocalPath (Join-Path $root 'host')
$binary = Get-TendrilLocalPath (Join-Path $root 'bin\tendril-host.exe')
$removed = @()
if (Get-Service -Name TendrilHost -ErrorAction SilentlyContinue) {
    Stop-Service -Name TendrilHost -ErrorAction SilentlyContinue
    (Get-Service TendrilHost).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
    & sc.exe delete TendrilHost | Out-Null
    $deadline = (Get-Date).AddSeconds(30)
    while (Get-Service -Name TendrilHost -ErrorAction SilentlyContinue) {
        if ((Get-Date) -gt $deadline) { throw 'Service deletion pending; complete it, then re-run with -RemoveState if state removal was intended' }
        Start-Sleep -Milliseconds 500
    }
    $removed += 'service:TendrilHost'
}
if (Get-NetFirewallRule -Name Tendril-Private-Broker -ErrorAction SilentlyContinue) {
    Remove-NetFirewallRule -Name Tendril-Private-Broker
    $removed += 'firewall:Tendril-Private-Broker'
}
$kept = @()
if ($RemoveState) {
    if (Get-Service -Name TendrilHost -ErrorAction SilentlyContinue) { throw 'Service deletion still pending; rerun with -RemoveState after it completes' }
    foreach ($path in @($binary, $state)) {
        if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Recurse -Force; $removed += "path:$path" }
    }
    if ((Test-Path -LiteralPath $root) -and -not (Get-ChildItem -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue)) {
        Remove-Item -LiteralPath $root -Recurse -Force
        $removed += "path:$root"
    }
} else {
    foreach ($path in @($binary, $state)) { if (Test-Path -LiteralPath $path) { $kept += $path } }
    if ($kept.Count -gt 0) { Write-Warning 'State and keys retained; deleting them ends the broker identity (enrolled endpoints must re-enroll). Re-run with -RemoveState to remove them.' }
}
[pscustomobject]@{ Removed = $removed; Retained = $kept; RemoveState = [bool]$RemoveState } | ConvertTo-Json
