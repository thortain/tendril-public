param(
    [Parameter(Mandatory)][string]$BinaryDirectory,
    [Parameter(Mandatory)][string]$PrivateAddress,
    [Parameter(Mandatory)][string]$PlaywrightModule,
    [Parameter(Mandatory)][string]$Chromium,
    [string]$NodeExecutable = 'node',
    [int]$EndpointPort = 19663,
    [int]$APIPort = 19664,
    [int]$DashboardPort = 9465
)
$ErrorActionPreference = 'Stop'
$bins = (Resolve-Path -LiteralPath $BinaryDirectory).Path
. (Join-Path $PSScriptRoot 'windows-background-common.ps1')
foreach ($name in @('tendril-host','tendril-endpoint','tendril-dashboard')) { Assert-TendrilGuiExecutable (Join-Path $bins ($name+'.exe')) }
foreach ($port in @($EndpointPort,$APIPort,$DashboardPort)) {
    if ($port -lt 1 -or $port -gt 65535 -or (Get-NetTCPConnection -State Listen -LocalPort $port -ErrorAction SilentlyContinue)) { throw 'Invalid or occupied fixture port' }
}
if (@(@($EndpointPort,$APIPort,$DashboardPort) | Select-Object -Unique).Count -ne 3) { throw 'Distinct fixture ports required' }
$ip = [Net.IPAddress]::Parse($PrivateAddress)
$b = $ip.GetAddressBytes()
if ($b.Length -ne 4 -or -not ($b[0] -eq 10 -or ($b[0] -eq 172 -and $b[1] -ge 16 -and $b[1] -le 31) -or ($b[0] -eq 192 -and $b[1] -eq 168))) { throw 'Private IPv4 address required' }
if (-not (Get-NetIPAddress -IPAddress $PrivateAddress -ErrorAction SilentlyContinue)) { throw 'Address must belong to this host' }
$scratchRoot = Join-Path $env:LOCALAPPDATA ('TendrilDev\device-fixtures\run-'+[guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $scratchRoot | Out-Null
$acl = [Security.AccessControl.DirectorySecurity]::new()
$acl.SetAccessRuleProtection($true,$false)
foreach ($sid in @([Security.Principal.WindowsIdentity]::GetCurrent().User.Value,'S-1-5-18','S-1-5-32-544')) {
    $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new([Security.Principal.SecurityIdentifier]::new($sid),'FullControl','ContainerInherit,ObjectInherit','None','Allow'))
}
Set-Acl -LiteralPath $scratchRoot -AclObject $acl
$processes = [Collections.Generic.List[object]]::new()
$cli = Join-Path $bins 'tendril.exe'
function Start-Fixture([string]$Name,[string]$Role,[string[]]$ArgumentList,[hashtable]$Environment = @{}) {
    $p = Start-Process -FilePath (Join-Path $bins ($Name+'.exe')) -ArgumentList $ArgumentList -Environment $Environment -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $scratchRoot ($Role+'.log'))
    $processes.Add($p)
    return $p
}
function Wait-Fixture([scriptblock]$Probe) {
    for ($attempt=0;$attempt -lt 50;$attempt++) {
        if (& $Probe) { return }
        Start-Sleep -Milliseconds 200
    }
    throw 'Fixture did not become ready'
}
try {
    & $cli init -state "$scratchRoot\host" -listen "${PrivateAddress}:$EndpointPort" -api "127.0.0.1:$APIPort" -server-name fixture.example.invalid -allow-cidr "$PrivateAddress/32" -out "$scratchRoot\client.json" | Out-Null
    if ($LASTEXITCODE) { throw 'Fixture initialization failed' }
    $null = Start-Fixture tendril-host host @('-config',"`"$scratchRoot\host\host.json`"")
    Wait-Fixture { & $cli devices -config "$scratchRoot\client.json" 2>$null | Out-Null; $LASTEXITCODE -eq 0 }
    $devices = @()
    foreach ($role in @('primary','readonly','offline','revoked')) {
        $epRoot = Join-Path $scratchRoot $role
        $epHome = Join-Path $scratchRoot ('files\'+$role)
        New-Item -ItemType Directory -Path $epRoot,$epHome | Out-Null
        $caps = if ($role -eq 'readonly') { @('files.read','files.stat','files.list') } else { @('exec','files.read','files.stat','files.list','files.write') }
        $profile = if ($role -eq 'readonly') { 'read-only' } else { 'operator' }
        @{name=('QA '+$role);route='native';profile=$profile;capabilities=$caps} | ConvertTo-Json | Set-Content "$epRoot\spec.json"
        & $cli enroll -config "$scratchRoot\client.json" -file "$epRoot\spec.json" -out "$epRoot\ticket.json" | Out-Null
        if ($LASTEXITCODE) { throw 'Fixture enrollment failed' }
        $ticket = Get-Content "$epRoot\ticket.json" -Raw | ConvertFrom-Json
        [IO.File]::WriteAllText("$epRoot\token",$ticket.token)
        @{broker="${PrivateAddress}:$EndpointPort";server_name='fixture.example.invalid';name=('QA '+$role);route='native';profile=$profile;ca_file="$scratchRoot\host\ca.pem";cert_file="$epRoot\cert.pem";key_file="$epRoot\key.pem";token_file="$epRoot\token";state_dir="$epRoot\state"} | ConvertTo-Json | Set-Content "$epRoot\config.json"
        $p = Start-Fixture tendril-endpoint $role @('-config',"`"$epRoot\config.json`"") @{USERPROFILE=$epHome}
        Wait-Fixture { $inventory = & $cli devices -config "$scratchRoot\client.json" | ConvertFrom-Json; [bool]@($inventory | Where-Object { $_.name -eq ('QA '+$role) -and $_.online }).Count }
        $inventory = & $cli devices -config "$scratchRoot\client.json" | ConvertFrom-Json
        $device = @($inventory | Where-Object { $_.name -eq ('QA '+$role) })[0]
        if ($device.identity.home -ne $epHome) { throw 'Fixture account home was not observed' }
        $devices += @{id=$device.device_id;role=$role;route='native';profile=$profile}
        if ($role -eq 'revoked') {
            @{device_id=$device.device_id;route='native'} | ConvertTo-Json | Set-Content "$epRoot\revoke.json"
            & $cli revoke -config "$scratchRoot\client.json" -file "$epRoot\revoke.json" | Out-Null
            if ($LASTEXITCODE) { throw 'Fixture revocation failed' }
        }
        if ($role -in @('offline','revoked')) { Stop-Process -InputObject $p -ErrorAction SilentlyContinue; $p.WaitForExit(5000) | Out-Null }
    }
    $null = Start-Fixture tendril-dashboard dashboard @('-config',"`"$scratchRoot\client.json`"",'-state-dir',"`"$scratchRoot\dashboard`"",'-listen',"127.0.0.1:$DashboardPort")
    Wait-Fixture { [bool](Get-NetTCPConnection -State Listen -LocalAddress 127.0.0.1 -LocalPort $DashboardPort -ErrorAction SilentlyContinue) }
    @{disposable_device_fixture=$true;runtime=$scratchRoot;port=$DashboardPort;devices=$devices} | ConvertTo-Json -Depth 5 | Set-Content "$scratchRoot\runtime.json"
    & $NodeExecutable (Join-Path $PSScriptRoot 'device-details-browser.cjs') "$scratchRoot\runtime.json" $PlaywrightModule $Chromium "$scratchRoot\evidence"
    if ($LASTEXITCODE) { throw 'Device browser acceptance failed' }
} finally {
    foreach ($p in $processes) { $p.Refresh(); if (-not $p.HasExited) { Stop-Process -InputObject $p -ErrorAction SilentlyContinue } }
    foreach ($p in $processes) { $p.WaitForExit(5000) | Out-Null; $p.Dispose() }
    Write-Output ('Protected fixture evidence retained at: '+$scratchRoot)
}
