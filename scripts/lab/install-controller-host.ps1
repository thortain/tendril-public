param(
    [Parameter(Mandatory=$true)][string]$BindAddress,
    [Parameter(Mandatory=$true)][string]$AllowedSubnet,
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Tendril'),
    [string]$ConfigPath = '',
    [ValidateRange(1,65535)][int]$EndpointPort = 9443,
    [ValidateRange(1,65535)][int]$ApiPort = 9444,
    [string]$ExpectedComputerName = ''
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
. (Join-Path $PSScriptRoot 'windows-service-common.ps1')
Assert-TendrilAdministrator
if ($ExpectedComputerName -and $env:COMPUTERNAME -ine $ExpectedComputerName) { throw 'Unexpected target computer' }
$root = Get-TendrilLocalPath $RuntimeRoot
$state = Get-TendrilLocalPath (Join-Path $root 'host')
$binary = Get-TendrilLocalPath (Join-Path $root 'bin\tendril-host.exe')
if (-not $ConfigPath) { $ConfigPath = Join-Path $state 'host.json' }
$ConfigPath = Get-TendrilLocalPath $ConfigPath
Assert-TendrilChild $root $ConfigPath
Get-TendrilPrivateRange ($BindAddress + '/32')
Get-TendrilPrivateRange $AllowedSubnet
if (-not (Get-NetIPAddress -AddressFamily IPv4 | Where-Object IPAddress -eq $BindAddress)) { throw 'BindAddress is not assigned to a local interface' }
if ($EndpointPort -eq $ApiPort) { throw 'Endpoint and client API ports must differ' }
foreach ($path in @($binary, $ConfigPath)) { if (-not (Test-Path -LiteralPath $path -PathType Leaf)) { throw 'Stage the initialized configuration and binary before installation' } }
$config = Get-Content -LiteralPath $ConfigPath -Raw | ConvertFrom-Json
if ($config.listen -ne ($BindAddress + ':' + $EndpointPort) -or $config.api -ne ('127.0.0.1:' + $ApiPort) -or [IO.Path]::GetFullPath($config.state_dir) -ine $state) { throw 'Staged broker configuration does not match the explicit private listener, loopback API, and state directory' }
if (@($config.allowed_cidrs).Count -ne 1 -or $config.allowed_cidrs[0] -ne $AllowedSubnet) { throw 'Staged broker allowed_cidrs must match AllowedSubnet' }
if (Get-NetTCPConnection -State Listen -LocalPort $EndpointPort,$ApiPort -ErrorAction SilentlyContinue) { throw 'Selected broker ports are occupied' }
if (Get-Service -Name TendrilHost -ErrorAction SilentlyContinue) { throw 'Service already exists; use the scoped update helper' }
if (Get-NetFirewallRule -Name Tendril-Private-Broker -ErrorAction SilentlyContinue) { throw 'Existing firewall rule requires operator review' }
Set-TendrilDirectoryAcl $root 'ReadAndExecute'
Set-TendrilDirectoryAcl $state 'Modify'
Set-TendrilDirectoryAcl (Split-Path -Parent $binary) 'ReadAndExecute'
$credential = New-Object Management.Automation.PSCredential('NT AUTHORITY\LocalService', (New-Object Security.SecureString))
New-Service -Name TendrilHost -DisplayName 'Tendril Host' -Description 'Private broker and authenticated loopback client API' -BinaryPathName ('"{0}" -service -config "{1}"' -f $binary,$ConfigPath) -Credential $credential -StartupType Automatic | Out-Null
& sc.exe failure TendrilHost reset= 86400 actions= restart/5000/restart/15000/restart/60000 | Out-Null
Enable-TendrilReportedFailureRecovery -Name TendrilHost
if ($LASTEXITCODE -ne 0) { throw 'Could not configure service recovery' }
New-NetFirewallRule -Name Tendril-Private-Broker -DisplayName 'Tendril private broker' -Direction Inbound -Action Allow -Protocol TCP -LocalAddress $BindAddress -LocalPort $EndpointPort -RemoteAddress $AllowedSubnet -Program $binary -Profile Any | Out-Null
Start-Service TendrilHost
Get-CimInstance Win32_Service -Filter "Name='TendrilHost'" | Select-Object Name,State,StartMode,StartName | ConvertTo-Json
