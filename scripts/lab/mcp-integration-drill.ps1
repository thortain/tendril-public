param(
    [Parameter(Mandatory)][string]$BinaryDirectory,
    [Parameter(Mandatory)][string]$Python,
    [Parameter(Mandatory)][string]$PrivateAddress,
    [string]$GoExecutable = 'go',
    [int]$EndpointPort = 19653,
    [int]$APIPort = 19654,
    [int]$MCPPort = 9473
)
$ErrorActionPreference = 'Stop'
$bins = (Resolve-Path -LiteralPath $BinaryDirectory).Path
$Python = (Resolve-Path -LiteralPath $Python).Path
foreach ($port in @($EndpointPort,$APIPort,$MCPPort)) {
    if (Get-NetTCPConnection -State Listen -LocalPort $port -ErrorAction SilentlyContinue) { throw 'Fixture port is already occupied' }
}
$ip = [Net.IPAddress]::Parse($PrivateAddress)
$b = $ip.GetAddressBytes()
if ($b.Length -ne 4 -or -not ($b[0] -eq 10 -or ($b[0] -eq 172 -and $b[1] -ge 16 -and $b[1] -le 31) -or ($b[0] -eq 192 -and $b[1] -eq 168))) { throw 'Explicit private IPv4 address required' }
if (-not (Get-NetIPAddress -IPAddress $PrivateAddress -ErrorAction SilentlyContinue)) { throw 'Address must belong to this host' }
$scratchRoot = Join-Path $env:LOCALAPPDATA ('TendrilDev\mcp-fixtures\run-'+[guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $scratchRoot | Out-Null
# Protect the fresh fixture BEFORE writing any credentials. No inherited users.
$acl = [Security.AccessControl.DirectorySecurity]::new()
$acl.SetAccessRuleProtection($true,$false)
foreach ($sid in @([Security.Principal.WindowsIdentity]::GetCurrent().User.Value,'S-1-5-18','S-1-5-32-544')) {
    $rule = [Security.AccessControl.FileSystemAccessRule]::new([Security.Principal.SecurityIdentifier]::new($sid),'FullControl','ContainerInherit,ObjectInherit','None','Allow')
    $acl.AddAccessRule($rule)
}
Set-Acl -LiteralPath $scratchRoot -AclObject $acl
$processes = [Collections.Generic.List[object]]::new()
$cli = Join-Path $bins 'tendril.exe'
function Start-Fixture([string]$Name,[string[]]$ArgumentList,[hashtable]$Environment = @{}) {
    $p = Start-Process -FilePath (Join-Path $bins ($Name+'.exe')) -ArgumentList $ArgumentList -Environment $Environment -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $scratchRoot ($Name+'.log'))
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
    $null = Start-Fixture tendril-host @('-config',"`"$scratchRoot\host\host.json`"")
    Wait-Fixture { & $cli devices -config "$scratchRoot\client.json" 2>$null | Out-Null; $LASTEXITCODE -eq 0 }
    New-Item -ItemType Directory -Path "$scratchRoot\endpoint","$scratchRoot\files with spaces" | Out-Null
    @{name='MCP fixture';route='native';profile='operator';capabilities=@('exec','files.read','files.stat','files.list','files.write','transfer')} | ConvertTo-Json | Set-Content "$scratchRoot\spec.json"
    & $cli enroll -config "$scratchRoot\client.json" -file "$scratchRoot\spec.json" -out "$scratchRoot\ticket.json" | Out-Null
    if ($LASTEXITCODE) { throw 'Fixture enrollment failed' }
    $ticket = Get-Content "$scratchRoot\ticket.json" -Raw | ConvertFrom-Json
    [IO.File]::WriteAllText("$scratchRoot\endpoint\token",$ticket.token)
    @{broker="${PrivateAddress}:$EndpointPort";server_name='fixture.example.invalid';name='MCP fixture';route='native';profile='operator';ca_file="$scratchRoot\host\ca.pem";cert_file="$scratchRoot\endpoint\cert.pem";key_file="$scratchRoot\endpoint\key.pem";token_file="$scratchRoot\endpoint\token";state_dir="$scratchRoot\endpoint\state"} | ConvertTo-Json | Set-Content "$scratchRoot\endpoint\config.json"
    $null = Start-Fixture tendril-endpoint @('-config',"`"$scratchRoot\endpoint\config.json`"") @{USERPROFILE="$scratchRoot\files with spaces"}
    Wait-Fixture { $ds = & $cli devices -config "$scratchRoot\client.json" | ConvertFrom-Json; @($ds | Where-Object online).Count -eq 1 }
    $device = @(& $cli devices -config "$scratchRoot\client.json" | ConvertFrom-Json)[0]
    $token = [Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
    [IO.File]::WriteAllText("$scratchRoot\mcp.token",$token)
    $null = Start-Fixture tendril-mcp @('-config',"`"$scratchRoot\client.json`"",'-transport','http','-listen',"127.0.0.1:$MCPPort",'-http-token-file',"`"$scratchRoot\mcp.token`"")
    Wait-Fixture { [bool](Get-NetTCPConnection -State Listen -LocalAddress 127.0.0.1 -LocalPort $MCPPort -ErrorAction SilentlyContinue) }
    $manifest = @{disposable_mcp_fixture=$true;mcp=(Join-Path $bins 'tendril-mcp.exe');config="$scratchRoot\client.json";http_url="http://127.0.0.1:$MCPPort/mcp";http_token_file="$scratchRoot\mcp.token";device_id=$device.device_id;scratch="$scratchRoot\files with spaces";powershell=(Join-Path $PSHOME 'pwsh.exe')}
    $manifest | ConvertTo-Json | Set-Content "$scratchRoot\fixture.json"
    # Export paths only; validate JSON/TOML parsing with the independent runtime.
    $export = Start-Process -FilePath $manifest.mcp -ArgumentList @('-config',"`"$scratchRoot\client.json`"",'-export-integration',"`"$scratchRoot\bundle`"") -WindowStyle Hidden -PassThru -Wait -RedirectStandardError "$scratchRoot\export.log"
    if ($export.ExitCode) { throw 'Integration export failed' }
    foreach ($mode in @('auto','legacy')) {
        foreach ($transport in @('stdio','http')) {
            & $Python (Join-Path $PSScriptRoot 'mcp-sdk-acceptance.py') --fixture "$scratchRoot\fixture.json" --transport $transport --mode $mode
            if ($LASTEXITCODE) { throw "Independent SDK acceptance failed: $transport/$mode" }
        }
    }
    $response = Invoke-WebRequest -Uri $manifest.http_url -SkipHttpErrorCheck -NoProxy
    if ($response.StatusCode -ne 401) { throw 'Unauthenticated HTTP was not rejected' }
    $response = Invoke-WebRequest -Uri $manifest.http_url -Headers @{Authorization="Bearer $token";Origin='https://example.invalid'} -SkipHttpErrorCheck -NoProxy
    if ($response.StatusCode -ne 403) { throw 'Foreign Origin was not rejected' }
    & $GoExecutable run (Join-Path $PSScriptRoot 'mcp-go-acceptance.go') -fixture "$scratchRoot\fixture.json"
    if ($LASTEXITCODE) { throw 'Go SDK acceptance failed' }
    Write-Output 'Observed: HTTP authentication/origin rejection; listener is loopback-only.'
} finally {
    # Process objects belong to this invocation. Never kill by image/name or a
    # stale PID checkpoint. Keep protected evidence; no recursive removal.
    foreach ($p in $processes) {
        $p.Refresh()
        if (-not $p.HasExited) { Stop-Process -InputObject $p -ErrorAction SilentlyContinue }
    }
    foreach ($p in $processes) { $p.WaitForExit(5000) | Out-Null; $p.Dispose() }
    Write-Output ('Private fixture evidence retained at: '+$scratchRoot)
}
