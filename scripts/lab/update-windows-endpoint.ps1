param(
    [Parameter(Mandatory=$true)][string]$SourceBinary,
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Tendril'),
    [string]$ConfigPath = '',
    [string]$ExpectedComputerName = '',
    [string]$Envelope = '',
    [string]$PubKey = '',
    [string]$VerifyConfig = '',
    [string]$VerifyDevice = ''
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'windows-service-common.ps1')
Assert-TendrilAdministrator
if ($ExpectedComputerName -and $env:COMPUTERNAME -ine $ExpectedComputerName) { throw 'Unexpected target computer' }
$root = Get-TendrilLocalPath $RuntimeRoot
if (-not $ConfigPath) { $ConfigPath = Join-Path $root 'endpoint.json' }
$ConfigPath = Get-TendrilLocalPath $ConfigPath
Assert-TendrilChild $root $ConfigPath
Update-TendrilServiceBinary -Name 'TendrilEndpoint' -Binary (Get-TendrilLocalPath (Join-Path $root 'tendril-endpoint.exe')) -Source (Get-TendrilLocalPath $SourceBinary) -Config $ConfigPath -History (Get-TendrilLocalPath (Join-Path $root 'history')) -Envelope $Envelope -PubKey $PubKey -VerifyConfig $(if ($VerifyConfig) { Get-TendrilLocalPath $VerifyConfig } else { '' }) -VerifyDevice $VerifyDevice
