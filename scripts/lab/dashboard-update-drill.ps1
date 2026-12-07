param(
    [Parameter(Mandatory)][string]$BinaryDirectory,
    [Parameter(Mandatory)][string]$Candidate,
    [Parameter(Mandatory)][string]$PrivateAddress,
    [Parameter(Mandatory)][string]$PlaywrightModule,
    [Parameter(Mandatory)][string]$Chromium,
    [string]$DashboardExecutable,
    [string]$NodeExecutable = 'node',
    [int]$EndpointPort = 19683,
    [int]$APIPort = 19684,
    [int]$DashboardPort = 9483
)
$ErrorActionPreference = 'Stop'
$bins = (Resolve-Path -LiteralPath $BinaryDirectory).Path
$candidatePath = (Resolve-Path -LiteralPath $Candidate).Path
. (Join-Path $PSScriptRoot 'windows-background-common.ps1')
foreach ($name in @('tendril-host','tendril-endpoint','tendril-updater','tendril-dashboard')) { Assert-TendrilGuiExecutable (Join-Path $bins ($name+'.exe')) }
if (!$DashboardExecutable) { $DashboardExecutable = Join-Path $bins 'tendril-dashboard.exe' }
$DashboardExecutable = (Resolve-Path -LiteralPath $DashboardExecutable).Path
Assert-TendrilGuiExecutable $DashboardExecutable
Assert-TendrilGuiExecutable $candidatePath
if ((Split-Path $candidatePath -Leaf) -ne 'tendril-endpoint.exe') { throw 'Candidate must be a tendril-endpoint.exe binary.' }
$addresses = @($EndpointPort,$APIPort,$DashboardPort)
if (@($addresses | Select-Object -Unique).Count -ne 3) { throw 'Fixture ports must be distinct.' }
foreach ($port in $addresses) {
    if ($port -lt 1 -or $port -gt 65535 -or (Get-NetTCPConnection -State Listen -LocalPort $port -ErrorAction SilentlyContinue)) { throw 'Invalid or occupied fixture port.' }
}
$ip = [Net.IPAddress]::Parse($PrivateAddress)
$octets = $ip.GetAddressBytes()
if ($octets.Length -ne 4 -or -not ($octets[0] -eq 10 -or ($octets[0] -eq 172 -and $octets[1] -ge 16 -and $octets[1] -le 31) -or ($octets[0] -eq 192 -and $octets[1] -eq 168))) { throw 'Private IPv4 address required.' }
if (-not (Get-NetIPAddress -IPAddress $PrivateAddress -ErrorAction SilentlyContinue)) { throw 'Private address must belong to this host.' }
$runtime = Join-Path $env:LOCALAPPDATA ('TendrilDev\dashboard-update\run-'+[guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $runtime | Out-Null
$acl = [Security.AccessControl.DirectorySecurity]::new()
$acl.SetAccessRuleProtection($true,$false)
foreach ($sid in @([Security.Principal.WindowsIdentity]::GetCurrent().User.Value,'S-1-5-18','S-1-5-32-544')) {
    $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new([Security.Principal.SecurityIdentifier]::new($sid),'FullControl','ContainerInherit,ObjectInherit','None','Allow'))
}
Set-Acl -LiteralPath $runtime -AclObject $acl
New-Item -ItemType Directory -Path "$runtime\host","$runtime\endpoint","$runtime\updater","$runtime\feed","$runtime\dashboard" | Out-Null
$processes = [Collections.Generic.List[object]]::new()
$cli = Join-Path $bins 'tendril.exe'
function Invoke-CLI([string[]]$Arguments) {
    $out = & $cli @Arguments
    if ($LASTEXITCODE -ne 0) { throw ('Tendril CLI failed: '+$Arguments[0]) }
    return $out
}
function Wait-For([scriptblock]$Check,[string]$Message,[int]$Seconds=60) {
    $deadline = [DateTime]::UtcNow.AddSeconds($Seconds)
    while ([DateTime]::UtcNow -lt $deadline) { if (& $Check) { return }; Start-Sleep -Milliseconds 300 }
    throw $Message
}
function Start-Owned([string]$Exe,[string[]]$ArgumentList,[string]$Log) {
    $p = Start-Process -FilePath $Exe -ArgumentList $ArgumentList -WindowStyle Hidden -PassThru -RedirectStandardError $Log
    $processes.Add($p)
    return $p
}
function Read-Build([string]$Path) {
    $b = & $Path -build-info | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0 -or -not $b.source_known -or $b.modified) { throw 'Drill requires clean binaries with embedded provenance.' }
    return $b
}
try {
    $baseline = Read-Build (Join-Path $bins 'tendril-endpoint.exe')
    $next = Read-Build $candidatePath
    if ([version]$next.version -le [version]$baseline.version -or $next.arch -ne $baseline.arch) { throw 'Candidate must be a newer build for the same architecture.' }

    Invoke-CLI @('init','-state',"$runtime\host",'-listen',"${PrivateAddress}:$EndpointPort",'-api',"127.0.0.1:$APIPort",'-server-name','fixture.invalid','-allow-cidr',"$PrivateAddress/32",'-out',"$runtime\client.json") | Out-Null
    $null = Start-Owned (Join-Path $bins 'tendril-host.exe') @('-config',"`"$runtime\host\host.json`"") "$runtime\host.log"
    Wait-For { & $cli devices -config "$runtime\client.json" 2>$null | Out-Null; $LASTEXITCODE -eq 0 } 'Private fixture broker did not become ready.' 30

    @{name='Dashboard update fixture';route='native';profile='operator';capabilities=@('exec','files.read','files.list','files.stat')} | ConvertTo-Json | Set-Content "$runtime\spec.json"
    Invoke-CLI @('enroll','-config',"$runtime\client.json",'-file',"$runtime\spec.json",'-out',"$runtime\ticket.json") | Out-Null
    $ticket = Get-Content "$runtime\ticket.json" -Raw | ConvertFrom-Json
    [IO.File]::WriteAllText("$runtime\endpoint\token.txt",$ticket.token)
    @{broker="${PrivateAddress}:$EndpointPort";server_name='fixture.invalid';name='Dashboard update fixture';route='native';profile='operator';ca_file="$runtime\host\ca.pem";cert_file="$runtime\endpoint\cert.pem";key_file="$runtime\endpoint\key.pem";token_file="$runtime\endpoint\token.txt";state_dir="$runtime\endpoint\state";presence_file="$runtime\endpoint\presence.json"} | ConvertTo-Json | Set-Content "$runtime\endpoint\endpoint.json"
    Copy-Item -LiteralPath (Join-Path $bins 'tendril-endpoint.exe') -Destination "$runtime\endpoint\tendril-endpoint.exe"
    # Complete enrollment before the independent supervisor loads the pinned
    # device identity and capability grant from the endpoint configuration.
    $initial = Start-Owned "$runtime\endpoint\tendril-endpoint.exe" @('-config',"`"$runtime\endpoint\endpoint.json`"") "$runtime\initial.log"
    Wait-For {
        $registered = Invoke-CLI @('devices','-config',"$runtime\client.json") | ConvertFrom-Json | Where-Object name -eq 'Dashboard update fixture'
        $registered.online -and $registered.device_id
    } 'Baseline endpoint did not enroll.' 40
    Stop-Process -InputObject $initial
    $initial.WaitForExit(5000) | Out-Null
    Invoke-CLI @('update','keygen','-key',"$runtime\signing.key",'-out',"$runtime\signing.pub") | Out-Null
    @{binary="$runtime\endpoint\tendril-endpoint.exe";endpoint_config="$runtime\endpoint\endpoint.json";state_dir="$runtime\updater\state";feed="$runtime\feed\release.json";public_key="$runtime\signing.pub";interval_seconds=900;supervisor_control=$true} | ConvertTo-Json | Set-Content "$runtime\updater.json"
    function Publish-Feed([string]$Source,[object]$Build) {
        $file = 'endpoint-'+$Build.version+'.exe'
        Copy-Item -LiteralPath $Source -Destination (Join-Path "$runtime\feed" $file) -Force
        @{component='tendril-endpoint';source_commit=$Build.commit;version=$Build.version;built=[DateTime]::UtcNow.ToString('o');expires=[DateTime]::UtcNow.AddHours(4).ToString('o');artifacts=@(@{os='windows';arch=$Build.arch;file=$file;sha256=(Get-FileHash -LiteralPath $Source).Hash.ToLowerInvariant();size=(Get-Item -LiteralPath $Source).Length})} | ConvertTo-Json -Depth 5 | Set-Content "$runtime\manifest.json"
        Invoke-CLI @('update','sign','-key',"$runtime\signing.key",'-file',"$runtime\manifest.json",'-out',"$runtime\feed\release.next") | Out-Null
        Move-Item -LiteralPath "$runtime\feed\release.next" -Destination "$runtime\feed\release.json" -Force
    }
    Publish-Feed (Join-Path $bins 'tendril-endpoint.exe') $baseline
    $null = Start-Owned (Join-Path $bins 'tendril-updater.exe') @('-config',"`"$runtime\updater.json`"") "$runtime\updater.log"
    Wait-For { if (-not (Test-Path "$runtime\endpoint\presence.json")) { return $false }; $p=Get-Content "$runtime\endpoint\presence.json" -Raw | ConvertFrom-Json; $p.state -eq 'Connected' -and $p.build.version -eq $baseline.version } 'Baseline endpoint did not connect.' 50
    $device = (Invoke-CLI @('devices','-config',"$runtime\client.json") | ConvertFrom-Json | Where-Object name -eq 'Dashboard update fixture').device_id
    if (-not $device) { throw 'Exact fixture device ID was not found.' }
    $null = Start-Owned $DashboardExecutable @('-config',"`"$runtime\client.json`"",'-state-dir',"`"$runtime\dashboard`"",'-listen',"127.0.0.1:$DashboardPort") "$runtime\dashboard.log"
    Wait-For { [bool](Get-NetTCPConnection -State Listen -LocalAddress 127.0.0.1 -LocalPort $DashboardPort -ErrorAction SilentlyContinue) } 'Loopback dashboard did not start.' 40

    # Let the baseline signed feed complete a real up-to-date check before publishing the candidate.
    Wait-For {
        if (-not (Test-Path "$runtime\endpoint\state\updater-public-status.json")) { return $false }
        $s = Get-Content "$runtime\endpoint\state\updater-public-status.json" -Raw | ConvertFrom-Json
        $s.state -eq 'ready' -and $s.result -eq 'up_to_date' -and $s.updated
    } 'Baseline signed feed did not complete an up-to-date check.' 60
    Wait-For {
        $current = Invoke-CLI @('devices','-config',"$runtime\client.json") | ConvertFrom-Json | Where-Object device_id -eq $device
        $current.updater.independent -and $current.updater.state -eq 'ready'
    } 'The independent updater did not connect.' 30
    Publish-Feed $candidatePath $next
    # Keep real harmless fixture work running across the update request. The
    # updater must wait for it, then replace the endpoint without killing it.
    @{request_id=[guid]::NewGuid().ToString('N');device_id=$device;route='native';profile='operator';operation='exec';executable=(Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe');args=@('-NoProfile','-NonInteractive','-Command','Start-Sleep -Seconds 40; Write-Output "work-completed"');timeout_ms=60000} | ConvertTo-Json | Set-Content "$runtime\active-work.json"
    $activeWork=Invoke-CLI @('submit','-config',"$runtime\client.json",'-file',"$runtime\active-work.json",'-wait','0s') | ConvertFrom-Json
    @{disposable_update_fixture=$true;runtime=$runtime;port=$DashboardPort;device_id=$device;baseline_version=$baseline.version;candidate_version=$next.version;candidate_commit=$next.commit} | ConvertTo-Json | Set-Content "$runtime\runtime.json"
    & $NodeExecutable (Join-Path $PSScriptRoot 'dashboard-update-browser.cjs') "$runtime\runtime.json" $PlaywrightModule $Chromium "$runtime\evidence"
    if ($LASTEXITCODE -ne 0) { throw 'Dashboard update browser acceptance failed.' }
    $work=Invoke-CLI @('job','-config',"$runtime\client.json",'-id',$activeWork.job_id) | ConvertFrom-Json
    if ($work.state -ne 'succeeded' -or $work.result.exit_code -ne 0) { throw 'Update interrupted the running fixture command.' }
    $browserEvidence = Get-Content "$runtime\evidence\browser-result.json" -Raw | ConvertFrom-Json
    $installJob = Invoke-CLI @('job','-config',"$runtime\client.json",'-id',$browserEvidence.installed.job_id) | ConvertFrom-Json
    $recoveryJob = Invoke-CLI @('job','-config',"$runtime\client.json",'-id',$browserEvidence.lost_reply_recovery.job_id) | ConvertFrom-Json
    if ($installJob.state -ne 'succeeded' -or $installJob.request.operation -ne 'agent.update' -or $installJob.request.device_id -ne $device) { throw 'Durable update job did not match the exact fixture target and operation.' }
    if ($recoveryJob.state -ne 'succeeded' -or $recoveryJob.request.operation -ne 'agent.update' -or $recoveryJob.request.device_id -ne $device -or $recoveryJob.request.request_id -ne $browserEvidence.lost_reply_recovery.request_id) { throw 'Lost-response recovery did not resolve to its exact retained update job.' }
    $installedHash = (Get-FileHash -LiteralPath "$runtime\endpoint\tendril-endpoint.exe").Hash.ToLowerInvariant()
    $candidateHash = (Get-FileHash -LiteralPath $candidatePath).Hash.ToLowerInvariant()
    if ($installedHash -ne $candidateHash) { throw 'Installed bytes differ from the signed candidate.' }
    $status = Get-Content "$runtime\endpoint\state\updater-public-status.json" -Raw | ConvertFrom-Json
    if ($status.result -ne 'up_to_date' -or $status.attempt_id -ne $recoveryJob.job_id) { throw 'Final supervisor readback does not prove the recovered up-to-date attempt.' }
    @{device_id=$device;installed_version=$next.version;installed_commit=$next.commit;candidate_sha256=$candidateHash;installed_sha256=$installedHash;update_job_id=$installJob.job_id;update_job_state=$installJob.state;recovery_job_id=$recoveryJob.job_id;recovery_job_state=$recoveryJob.state;supervisor_attempt_id=$status.attempt_id;supervisor_result=$status.result;browser_posts=@($browserEvidence.posts).Count;forbidden_dispatches=0} | ConvertTo-Json | Set-Content "$runtime\evidence\acceptance-result.json"
    Write-Output 'Durable update job, exact supervisor attempt, candidate version/commit, installed hash, retained recovery job and up_to_date result verified.'
} finally {
    # Stop supervisors before checking children so none can respawn during cleanup.
    foreach ($p in $processes) { $p.Refresh(); if (-not $p.HasExited) { Stop-Process -InputObject $p -ErrorAction SilentlyContinue } }
    # The updater-owned endpoint is identified by its protected presence record and exact image/config paths.
    $presenceFile = "$runtime\endpoint\presence.json"
    if (Test-Path $presenceFile) {
        try {
            $endpointPid = [int](Get-Content $presenceFile -Raw | ConvertFrom-Json).pid
            $ownedChild = Get-CimInstance Win32_Process -Filter ("ProcessId="+$endpointPid) -ErrorAction SilentlyContinue
            if ($ownedChild -and [IO.Path]::GetFullPath($ownedChild.ExecutablePath) -eq [IO.Path]::GetFullPath("$runtime\endpoint\tendril-endpoint.exe") -and $ownedChild.CommandLine.Contains("$runtime\endpoint\endpoint.json")) {
                Stop-Process -Id $endpointPid -ErrorAction SilentlyContinue
            }
        } catch { Write-Warning 'Could not prove ownership of the updater child from its protected presence record; left it running.' }
    }
    # Only these directly created fixture PIDs and the verified updater child are stopped; evidence remains.
    foreach ($p in $processes) { $p.WaitForExit(5000) | Out-Null; $p.Dispose() }
    Write-Output ('Protected update fixture evidence retained at: '+$runtime)
}
