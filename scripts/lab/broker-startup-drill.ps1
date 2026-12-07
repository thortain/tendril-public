# Disposable native SCM rehearsal. Never restarts an installed Tendril service.
# Build HostBinary with -ldflags "-H=windowsgui -X main.serviceName=<ServiceName>".
param(
    [Parameter(Mandatory)][string]$HostBinary,
    [Parameter(Mandatory)][string]$ClientBinary,
    [Parameter(Mandatory)][string]$ServiceName,
    [Parameter(Mandatory)][string]$BindAddress,
    [Parameter(Mandatory)][string]$ResultPath
)
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot\windows-service-common.ps1"
Assert-TendrilAdministrator
if ($ServiceName -notmatch '^TendrilHostTest-[a-f0-9]{32}$') { throw 'An exclusively named disposable service is required' }
if (Get-Service $ServiceName -ErrorAction SilentlyContinue) { throw 'Fixture service already exists' }
Get-TendrilPrivateRange ($BindAddress + '/32')
if (-not (Get-NetIPAddress -AddressFamily IPv4 -IPAddress $BindAddress -ErrorAction SilentlyContinue)) { throw 'Fixture bind address must be assigned locally' }
$sourceHost = Get-TendrilLocalPath $HostBinary
$sourceClient = Get-TendrilLocalPath $ClientBinary
$result = Get-TendrilLocalPath $ResultPath
$scratch = Join-Path $env:ProgramData $ServiceName
if (Test-Path -LiteralPath $scratch) { throw 'Fixture scratch already exists' }
New-Item -ItemType Directory -Path $scratch | Out-Null
$binary = Join-Path $scratch 'tendril-host.exe'
$cli = Join-Path $scratch 'tendril.exe'
$state = Join-Path $scratch 'state'
$client = Join-Path $scratch 'client.json'
$config = Join-Path $state 'host.json'
$created = $false
$occupied = $null
$receipt = [ordered]@{ service=$ServiceName; started_utc=[DateTime]::UtcNow.ToString('o'); passed=$false; rebooted=$false }
function Wait-Fixture([string]$Wanted, [int]$Seconds=20) {
    $deadline = [DateTime]::UtcNow.AddSeconds($Seconds)
    while ([DateTime]::UtcNow -lt $deadline) {
        $value = Get-CimInstance Win32_Service -Filter ("Name='" + $ServiceName + "'")
        if ($value.State -eq $Wanted) { return $value }
        Start-Sleep -Milliseconds 200
    }
    throw "Fixture never reached $Wanted"
}
try {
    Copy-Item -LiteralPath $sourceHost -Destination $binary
    Copy-Item -LiteralPath $sourceClient -Destination $cli
    $deviceProbe = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Parse($BindAddress),0)
    $deviceProbe.Start()
    $devicePort = $deviceProbe.LocalEndpoint.Port
    $deviceProbe.Stop()
    $occupied = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0)
    $occupied.Start()
    $apiPort = $occupied.LocalEndpoint.Port
    & $cli init -out $client -state $state -listen "${BindAddress}:$devicePort" -api "127.0.0.1:$apiPort" -server-name tendril.test -allow-cidr ($BindAddress+'/32') | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Fixture init failed' }
    Set-TendrilDirectoryAcl $scratch 'ReadAndExecute'
    Set-TendrilDirectoryAcl $state 'Modify'
    $credential = [Management.Automation.PSCredential]::new('NT AUTHORITY\LocalService',[Security.SecureString]::new())
    New-Service -Name $ServiceName -BinaryPathName ('"{0}" -service -config "{1}"' -f $binary,$config) -Credential $credential -StartupType Manual | Out-Null
    $created = $true
    & sc.exe failure $ServiceName reset= 86400 actions= restart/1000/restart/2000/restart/3000 | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Fixture recovery actions failed' }
    Enable-TendrilReportedFailureRecovery $ServiceName
    $receipt.failure_flag_verified = $true
    try { Start-Service $ServiceName -ErrorAction Stop; throw 'Occupied API incorrectly reached Running' }
    catch { if ((Get-Service $ServiceName).Status -eq 'Running') { throw } }
    $stopped = Wait-Fixture Stopped
    $receipt.failed_start_exit_code = $stopped.ExitCode
    $log = Join-Path $state 'tendril-host-startup-failure.log'
    if (-not (Test-Path -LiteralPath $log) -or (Get-Content -LiteralPath $log -Raw) -notmatch 'client API bind:') { throw 'API bind error was not retained' }
    if ($stopped.ExitCode -eq 0) { throw 'Failed startup reported success' }
    $receipt.partial_start_refused_and_logged = $true
    $deviceProbe.Start(); $deviceProbe.Stop()
    $receipt.partial_listener_released = $true
    $occupied.Stop(); $occupied = $null
    # Observe recovery if SCM has applied the flag already. Microsoft documents
    # that flag changes may take effect only at system startup; no reboot here.
    try { $running = Wait-Fixture Running 12; $receipt.reported_failure_recovery_observed = $true }
    catch {
        $receipt.reported_failure_recovery_observed = $false
        Start-Service $ServiceName
        $running = Wait-Fixture Running
    }
    & $cli devices -config $client | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Running service did not answer authenticated discovery' }
    $listeners = @(Get-NetTCPConnection -State Listen -OwningProcess $running.ProcessId)
    if (-not ($listeners | Where-Object { $_.LocalAddress -eq $BindAddress -and $_.LocalPort -eq $devicePort })) { throw 'Private listener missing' }
    if (-not ($listeners | Where-Object { $_.LocalAddress -eq '127.0.0.1' -and $_.LocalPort -eq $apiPort })) { throw 'Loopback API listener missing' }
    if ($listeners | Where-Object { $_.LocalAddress -eq '0.0.0.0' -or $_.LocalAddress -eq '::' }) { throw 'Unexpected wildcard listener' }
    $receipt.both_listeners_and_authenticated_api = $true
    $before = (Get-FileHash -LiteralPath $log).Hash
    Stop-Service $ServiceName
    $clean = Wait-Fixture Stopped
    Start-Sleep -Seconds 5
    if ((Get-Service $ServiceName).Status -ne 'Stopped' -or $clean.ExitCode -ne 0) { throw 'Operator stop restarted or reported failure' }
    if ((Get-FileHash -LiteralPath $log).Hash -ne $before) { throw 'Operator stop polluted the failure log' }
    $receipt.clean_stop_stays_stopped = $true
    $receipt.passed = $true
} catch {
    $receipt.error = $_.Exception.Message
    throw
} finally {
    if ($occupied) { $occupied.Stop() }
    if ($created) {
        & sc.exe failure $ServiceName reset= 0 actions= '""' | Out-Null
        Stop-Service $ServiceName -ErrorAction SilentlyContinue
        & sc.exe delete $ServiceName | Out-Null
    }
    $receipt.finished_utc = [DateTime]::UtcNow.ToString('o')
    # Protected scratch is retained as evidence. No recursive deletion or live
    # service/configuration discovery is part of this drill.
    $receipt | ConvertTo-Json | Set-Content -LiteralPath $result -Encoding utf8
}
