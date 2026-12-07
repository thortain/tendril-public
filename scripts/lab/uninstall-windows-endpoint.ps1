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
$binary = Get-TendrilLocalPath (Join-Path $root 'tendril-endpoint.exe')
$ConfigPath = Get-TendrilLocalPath (Join-Path $root 'endpoint.json')
$removed = @()
$managerConfig = Join-Path $root 'installation\manager.json'
$manager = Get-CimInstance Win32_Service -Filter "Name='TendrilInstallation'"
$ownedManager=$false
if (Test-Path -LiteralPath $managerConfig -PathType Leaf) {
    $installed = Get-Content -LiteralPath $managerConfig -Raw | ConvertFrom-Json
    if ($installed.endpoint_config -eq $ConfigPath -and $installed.installation.supervisor_binary -and -not $installed.installation.host_binary) {
        $paths = @((Join-Path $root 'installation\tendril-installation.exe'), (Join-Path $root 'installation\manager.exe'))
        $ownedManager=$true
        if ($manager) {
            $managed = $paths | Where-Object { $manager.PathName -ieq ('"{0}" -service -config "{1}"' -f $_,$managerConfig) }
            if (-not $managed) { throw 'Installation manager service action differs from the endpoint registration' }
            if ((Get-Service TendrilInstallation).Status -ne 'Stopped') {
                Stop-Service TendrilInstallation
                (Get-Service TendrilInstallation).WaitForStatus('Stopped',[TimeSpan]::FromSeconds(30))
            }
            & sc.exe delete TendrilInstallation | Out-Null
            if ($LASTEXITCODE -ne 0) { throw 'Could not remove the endpoint installation manager service' }
            $removed += 'service:TendrilInstallation'
        }
    } elseif ($installed.endpoint_config -eq $ConfigPath) {
        throw 'The installation manager also manages the controller; coordinate its removal before removing this endpoint'
    }
}
if (Get-Service -Name TendrilEndpoint -ErrorAction SilentlyContinue) {
    Stop-Service -Name TendrilEndpoint -ErrorAction SilentlyContinue
    (Get-Service TendrilEndpoint).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
    & sc.exe delete TendrilEndpoint | Out-Null
    $deadline = (Get-Date).AddSeconds(30)
    while (Get-Service -Name TendrilEndpoint -ErrorAction SilentlyContinue) {
        if ((Get-Date) -gt $deadline) { throw 'Service deletion pending; complete it, then re-run with -RemoveState if state removal was intended' }
        Start-Sleep -Milliseconds 500
    }
    $removed += 'service:TendrilEndpoint'
}
$kept = @()
if ($RemoveState) {
    if (Get-Service -Name TendrilEndpoint -ErrorAction SilentlyContinue) { throw 'Service deletion still pending; rerun with -RemoveState after it completes' }
    $statePaths = @()
    if (Test-Path -LiteralPath $ConfigPath -PathType Leaf) {
        $config = Get-Content -LiteralPath $ConfigPath -Raw | ConvertFrom-Json
        if ($config.state_dir) {
            $statePath = Get-TendrilLocalPath ([IO.Path]::GetFullPath($config.state_dir))
            Assert-TendrilChild $root $statePath
            $statePaths += $statePath
        }
    }
    if ($ownedManager) {
        if (Get-Service TendrilInstallation -ErrorAction SilentlyContinue) { throw 'Manager service removal is pending; preserve its state until it exits' }
        $privateManager = Get-TendrilLocalPath (Split-Path $managerConfig)
        Assert-TendrilChild $root $privateManager
        $statePaths += $privateManager
    }
    foreach ($path in (@($binary, $ConfigPath) + $statePaths)) {
        if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Recurse -Force; $removed += "path:$path" }
    }
    if ((Test-Path -LiteralPath $root) -and -not (Get-ChildItem -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue)) {
        Remove-Item -LiteralPath $root -Recurse -Force
        $removed += "path:$root"
    }
} else {
    foreach ($path in @($binary, $ConfigPath)) { if (Test-Path -LiteralPath $path) { $kept += $path } }
    if ($kept.Count -gt 0) { Write-Warning 'Endpoint configuration, keys and replay journal retained; they carry this device enrollment. Re-run with -RemoveState to remove them.' }
}
[pscustomobject]@{ Removed = $removed; Retained = $kept; RemoveState = [bool]$RemoveState } | ConvertTo-Json
