param(
    [Parameter(Mandatory)][string]$UpdaterBinary,
    [Parameter(Mandatory)][string]$UpdaterConfig
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'windows-service-common.ps1')
. (Join-Path $PSScriptRoot 'windows-background-common.ps1')
Assert-TendrilAdministrator
$binary = Get-TendrilLocalPath $UpdaterBinary
$config = Get-TendrilLocalPath $UpdaterConfig
Assert-TendrilGuiExecutable $binary
$c = Get-Content -LiteralPath $config -Raw | ConvertFrom-Json
$endpoint = Get-TendrilLocalPath $c.binary
$endpointConfig = Get-TendrilLocalPath $c.endpoint_config
$state = Get-TendrilLocalPath $c.state_dir
Assert-TendrilGuiExecutable $endpoint
# The config, public trust pin and executable directories must be writable only
# by the existing service account and administrators, not interactive users.
$service = Get-CimInstance Win32_Service -Filter "Name='TendrilEndpoint'"
if (-not $service -or $service.StartName -ne 'LocalSystem') { throw 'This helper supports the established LocalSystem TendrilEndpoint service only' }
$expected = '^"?' + [regex]::Escape($endpoint) + '"?\s+-service\s+-config\s+"?' + [regex]::Escape($endpointConfig) + '"?$'
if ($service.State -ne 'Running' -or $service.PathName -notmatch $expected) { throw 'Expected running endpoint service/configuration was not found; no service changed' }
foreach ($path in @($binary,$config,$endpoint,$endpointConfig,(Get-TendrilLocalPath $c.public_key),(Split-Path $binary),(Split-Path $endpoint),(Split-Path $config),$state)) {
    $acl = Get-Acl -LiteralPath $path
    foreach ($rule in $acl.Access) {
        $sid = $rule.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value
        $write = [Security.AccessControl.FileSystemRights]::Write -bor [Security.AccessControl.FileSystemRights]::Delete -bor [Security.AccessControl.FileSystemRights]::ChangePermissions -bor [Security.AccessControl.FileSystemRights]::TakeOwnership
        if ($rule.AccessControlType -eq 'Allow' -and ($rule.FileSystemRights -band $write) -and $sid -notin @('S-1-5-18','S-1-5-32-544')) { throw 'Updater trust and runtime paths must be protected against non-administrator writes' }
    }
}
function Invoke-Updater([string]$Mode) {
    $p = Start-Process -FilePath $binary -ArgumentList ('-config "'+$config+'" '+$Mode) -WindowStyle Hidden -Wait -PassThru
    if ($p.ExitCode -ne 0) { throw "Updater preflight failed: $Mode; service unchanged" }
}
Invoke-Updater '-check-config'
Invoke-Updater '-prepare-restart'
Enable-TendrilReportedFailureRecovery -Name TendrilEndpoint
# This leaves a nonce-bound drain acknowledgement; new work is disconnected.
$oldPresence = Get-Content -LiteralPath ((Get-Content -LiteralPath $endpointConfig -Raw | ConvertFrom-Json).presence_file) -Raw | ConvertFrom-Json
$previous = $service.PathName
$backup = Join-Path $state ('service-before-auto-'+[DateTime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ')+'.json')
@{path=$previous;account=$service.StartName} | ConvertTo-Json | Set-Content -LiteralPath $backup -Encoding utf8
$next = '"'+$binary+'" -service -config "'+$config+'"'
try {
    Stop-Service TendrilEndpoint
    (Get-Service TendrilEndpoint).WaitForStatus('Stopped',[TimeSpan]::FromSeconds(30))
    $result = Invoke-CimMethod -InputObject $service -MethodName Change -Arguments @{PathName=$next}
    if ($result.ReturnValue -ne 0) { throw 'Could not set updater service action' }
    Start-Service TendrilEndpoint
    (Get-Service TendrilEndpoint).WaitForStatus('Running',[TimeSpan]::FromSeconds(30))
    $presence = (Get-Content -LiteralPath $endpointConfig -Raw | ConvertFrom-Json).presence_file
    $deadline = [DateTime]::UtcNow.AddSeconds(60)
    $connected = $false
    while ([DateTime]::UtcNow -lt $deadline) {
        $s = Get-Content -LiteralPath $presence -Raw | ConvertFrom-Json
        if ($s.state -eq 'Connected' -and $s.pid -ne $oldPresence.pid -and $s.build.commit -eq $oldPresence.build.commit -and -not $s.build.modified -and ([DateTime]::UtcNow - [DateTime]$s.updated).TotalSeconds -lt 10) { $connected = $true; break }
        Start-Sleep -Milliseconds 500
    }
    if (-not $connected) { throw 'Supervisor started but endpoint did not reconnect; restoring previous action' }
} catch {
    $failure = $_
    Stop-Service TendrilEndpoint -ErrorAction SilentlyContinue
    (Get-Service TendrilEndpoint).WaitForStatus('Stopped',[TimeSpan]::FromSeconds(30))
    $restore = Invoke-CimMethod -InputObject (Get-CimInstance Win32_Service -Filter "Name='TendrilEndpoint'") -MethodName Change -Arguments @{PathName=$previous}
    if ($restore.ReturnValue -ne 0) { throw 'Could not restore the prior service action; use the recorded backup' }
    Start-Service TendrilEndpoint
    throw $failure
}
[pscustomobject]@{Service='TendrilEndpoint';State=(Get-Service TendrilEndpoint).Status.ToString();Recovery=$backup;Health='Verify a fresh Connected presence report and an actual remote operation'} | ConvertTo-Json
