param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Tendril'),
    [string]$ConfigPath = '',
    [string]$ExpectedComputerName = '',
    [string]$SignedUpdater = '',
    [string]$UpdaterSHA256 = '',
    [string]$PublicKey = '',
    [string]$PinFileSHA256 = ''
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'windows-service-common.ps1')
Assert-TendrilAdministrator
if ($ExpectedComputerName -and $env:COMPUTERNAME -ine $ExpectedComputerName) { throw 'Unexpected target computer' }
$root = Get-TendrilLocalPath $RuntimeRoot
$binary = Get-TendrilLocalPath (Join-Path $root 'tendril-endpoint.exe')
if (-not $ConfigPath) { $ConfigPath = Join-Path $root 'endpoint.json' }
$ConfigPath = Get-TendrilLocalPath $ConfigPath
Assert-TendrilChild $root $ConfigPath
foreach ($path in @($binary,$ConfigPath)) { if (-not (Test-Path -LiteralPath $path -PathType Leaf)) { throw 'Stage the endpoint binary and configuration first' } }
if (Get-Service TendrilEndpoint -ErrorAction SilentlyContinue) { throw 'Service already exists; use the scoped update helper' }
$updateInputs = @($SignedUpdater, $UpdaterSHA256, $PublicKey, $PinFileSHA256) | Where-Object { $_ }
if (@($updateInputs).Count -ne 0) {
    if (@($updateInputs).Count -ne 4 -or
        (Get-FileHash -LiteralPath $SignedUpdater -Algorithm SHA256).Hash -ne $UpdaterSHA256 -or
        (Get-FileHash -LiteralPath $PublicKey -Algorithm SHA256).Hash -ne $PinFileSHA256) { throw 'Stage the verified signed updater and publisher pin together' }
}
Set-TendrilDirectoryAcl $root
# Native service deliberately runs as LocalSystem for the selected admin grant.
New-Service -Name TendrilEndpoint -DisplayName 'Tendril Endpoint' -Description 'Outbound endpoint for the selected private broker' -BinaryPathName ('"{0}" -service -config "{1}"' -f $binary,$ConfigPath) -StartupType Automatic | Out-Null
& sc.exe failure TendrilEndpoint reset= 86400 actions= restart/5000/restart/15000/restart/60000 | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'Could not configure service recovery' }
Enable-TendrilReportedFailureRecovery -Name TendrilEndpoint
Start-Service TendrilEndpoint
if (@($updateInputs).Count -gt 0) {
    & (Join-Path $PSScriptRoot 'enable-windows-console-updates.ps1') -InstallDir $root -EndpointConfig $ConfigPath -SignedUpdater $SignedUpdater -UpdaterSHA256 $UpdaterSHA256 -PublicKey $PublicKey -PinFileSHA256 $PinFileSHA256
}
Get-CimInstance Win32_Service -Filter "Name='TendrilEndpoint'" | Select-Object Name,State,StartMode,StartName | ConvertTo-Json
