param(
 [Parameter(Mandatory)][string]$BinDirectory,
 [Parameter(Mandatory)][string]$Candidate,
 [Parameter(Mandatory)][string]$FailureCandidate,
 [int]$EndpointPort=20443,
 [int]$APIPort=20444
)
$ErrorActionPreference='Stop'
$bin=(Resolve-Path -LiteralPath $BinDirectory).Path
$cli=Join-Path $bin 'tendril.exe'
$root=Join-Path ([IO.Path]::GetTempPath()) ('Tendril-auto-drill-'+[guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $root | Out-Null
$hostProcess=$null
$updaterProcess=$null
function Native([string[]]$Arguments) {
 $result=& $cli @Arguments
 if ($LASTEXITCODE -ne 0) { throw ('CLI failed: '+$Arguments[0]) }
 return $result
}
function Wait-Until([scriptblock]$Check,[string]$Failure,[int]$Seconds=90) {
 $end=[DateTime]::UtcNow.AddSeconds($Seconds)
 while ([DateTime]::UtcNow -lt $end) {
  if (& $Check) { return }
  Start-Sleep -Milliseconds 500
 }
 throw $Failure
}
function Info([string]$Path) {
 $result=& $Path -build-info | ConvertFrom-Json
 if (-not $result.source_known -or $result.modified) { throw 'Drill requires clean builds with embedded source provenance' }
 return $result
}
$old=Info (Join-Path $bin 'tendril-endpoint.exe')
$new=Info $Candidate
$bad=Info $FailureCandidate
if ($old.version -eq $new.version -or $bad.version -eq $new.version) { throw 'Distinct increasing versions are required' }
$ip=(Get-NetIPAddress -AddressFamily IPv4 | Where-Object {$_.AddressState -eq 'Preferred' -and ($_.IPAddress -match '^192\.168\.' -or $_.IPAddress -match '^10\.')} | Select-Object -First 1).IPAddress
if (-not $ip) { throw 'A private interface is required for this isolated broker' }
try {
 Native @('init','-state',"$root\host",'-listen',"${ip}:$EndpointPort",'-api',"127.0.0.1:$APIPort",'-server-name','tendril.test','-allow-cidr',"$ip/32",'-out',"$root\client.json") | Out-Null
 $hostProcess=Start-Process -FilePath "$bin\tendril-host.exe" -ArgumentList ('-config "'+$root+'\host\host.json"') -WindowStyle Hidden -PassThru -RedirectStandardError "$root\host.log"
 Wait-Until { & $cli devices -config "$root\client.json" 2>$null | Out-Null; $LASTEXITCODE -eq 0 } 'Isolated broker did not start' 30
 New-Item -ItemType Directory -Path "$root\endpoint","$root\updater","$root\feed","$root\installed" | Out-Null
 @{name='Automatic update drill';route='native';profile='operator';capabilities=@('exec','files.read','files.write','files.list','files.stat')} | ConvertTo-Json | Set-Content "$root\spec.json"
 Native @('enroll','-config',"$root\client.json",'-file',"$root\spec.json",'-out',"$root\ticket.json") | Out-Null
 $ticket=Get-Content "$root\ticket.json" -Raw | ConvertFrom-Json
 [IO.File]::WriteAllText("$root\endpoint\token.txt",$ticket.token)
 @{broker="${ip}:$EndpointPort";server_name='tendril.test';name='Automatic update drill';route='native';profile='operator';ca_file="$root\host\ca.pem";cert_file="$root\endpoint\cert.pem";key_file="$root\endpoint\key.pem";token_file="$root\endpoint\token.txt";state_dir="$root\endpoint\state";presence_file="$root\endpoint\presence.json"} | ConvertTo-Json | Set-Content "$root\endpoint\endpoint.json"
 Copy-Item -LiteralPath "$bin\tendril-endpoint.exe" -Destination "$root\installed\tendril-endpoint.exe"
 Native @('update','keygen','-key',"$root\signing.key",'-out',"$root\signing.pub") | Out-Null
 @{binary="$root\installed\tendril-endpoint.exe";endpoint_config="$root\endpoint\endpoint.json";state_dir="$root\updater";feed="$root\feed\release.json";public_key="$root\signing.pub";interval_seconds=60} | ConvertTo-Json | Set-Content "$root\updater.json"
 function Publish([string]$Source,[object]$Build) {
  $file='endpoint-'+$Build.version+'.exe'
  Copy-Item -LiteralPath $Source -Destination "$root\feed\$file"
  @{component='tendril-endpoint';source_commit=$Build.commit;version=$Build.version;built=[DateTime]::UtcNow.ToString('o');expires=[DateTime]::UtcNow.AddHours(4).ToString('o');artifacts=@(@{os='windows';arch=$Build.arch;file=$file;sha256=(Get-FileHash -LiteralPath $Source).Hash.ToLowerInvariant();size=(Get-Item -LiteralPath $Source).Length})} | ConvertTo-Json -Depth 5 | Set-Content "$root\manifest.json"
  Native @('update','sign','-key',"$root\signing.key",'-file',"$root\manifest.json",'-out',"$root\feed\release.next") | Out-Null
  Move-Item -LiteralPath "$root\feed\release.next" -Destination "$root\feed\release.json" -Force
 }
 Publish "$bin\tendril-endpoint.exe" $old
 $updaterProcess=Start-Process -FilePath "$bin\tendril-updater.exe" -ArgumentList ('-config "'+$root+'\updater.json"') -WindowStyle Hidden -PassThru -RedirectStandardError "$root\updater.log"
 Wait-Until { if (-not (Test-Path "$root\endpoint\presence.json")) {return $false}; $s=Get-Content "$root\endpoint\presence.json" -Raw | ConvertFrom-Json; $s.state -eq 'Connected' -and $s.build.version -eq $old.version } 'Initial endpoint did not connect' 40
 $device=(Native @('devices','-config',"$root\client.json") | ConvertFrom-Json | Where-Object name -eq 'Automatic update drill').device_id
 if (-not $device) { throw 'Could not identify the exact drill device' }
 $jobScript="[IO.File]::AppendAllText('$root\invocations.txt', 'once'+[Environment]::NewLine); Start-Sleep -Seconds 25; Write-Output 'completed-before-update'"
 @{device_id=$device;route='native';profile='operator';request_id='auto-update-busy-job';operation='exec';executable='C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe';args=@('-NoProfile','-NonInteractive','-Command',$jobScript);timeout_ms=45000} | ConvertTo-Json -Depth 7 | Set-Content "$root\job.json"
 $job=Native @('submit','-config',"$root\client.json",'-file',"$root\job.json",'-wait','0s') | ConvertFrom-Json
 if (-not $job.job_id) { throw 'Job submission did not return a durable ID' }
 Publish $Candidate $new
 Wait-Until { Test-Path "$root\invocations.txt" } 'Real job never started' 15
 Start-Sleep -Seconds 17
 $during=Get-Content "$root\endpoint\presence.json" -Raw | ConvertFrom-Json
 if ($during.build.version -ne $old.version) { throw 'Update replaced the agent while its job was active' }
 Wait-Until { $s=Get-Content "$root\endpoint\presence.json" -Raw | ConvertFrom-Json; $s.state -eq 'Connected' -and $s.build.version -eq $new.version } 'Signed update did not reconnect' 100
 $completed=Native @('job','-config',"$root\client.json",'-id',$job.job_id) | ConvertFrom-Json
 if ($completed.state -ne 'succeeded') { throw 'The pre-update job did not retain its successful outcome' }
 if (@(Get-Content "$root\invocations.txt").Count -ne 1) { throw 'Work was executed more than once' }
 $candidateHash=(Get-FileHash -LiteralPath $Candidate).Hash
 if ((Get-FileHash -LiteralPath "$root\installed\tendril-endpoint.exe").Hash -ne $candidateHash) { throw 'Installed update differs from signed bytes' }
 Write-Output 'SIGNED_UPGRADE: real work completed once; candidate reconnected with matching source and bytes.'
 Publish $FailureCandidate $bad
 Wait-Until { if (-not (Test-Path "$root\updater\rejected.sha256")) {return $false}; $s=Get-Content "$root\endpoint\presence.json" -Raw | ConvertFrom-Json; $s.state -eq 'Connected' -and $s.build.version -eq $new.version -and (Get-FileHash "$root\installed\tendril-endpoint.exe").Hash -eq $candidateHash } 'Failing candidate was not restored and reconnected' 130
 @{device_id=$device;route='native';profile='operator';request_id='auto-update-after-rollback';operation='exec';executable='C:\Windows\System32\cmd.exe';args=@('/d','/c','echo recovered');timeout_ms=5000} | ConvertTo-Json -Depth 7 | Set-Content "$root\after.json"
 $after=Native @('submit','-config',"$root\client.json",'-file',"$root\after.json") | ConvertFrom-Json
 Wait-Until { $j=Native @('job','-config',"$root\client.json",'-id',$after.job_id) | ConvertFrom-Json; $j.state -eq 'succeeded' } 'Post-rollback remote execution failed' 20
 if (@(Get-Content "$root\invocations.txt").Count -ne 1) { throw 'The original job was replayed after rollback' }
 Write-Output 'ROLLBACK: prior bytes restored, matching endpoint reconnected, subsequent real execution succeeded.'
 [ordered]@{source_commit=$new.commit;from=$old.version;updated_to=$new.version;rejected=$bad.version;upgraded_sha256=$candidateHash.ToLowerInvariant();runtime=$root} | ConvertTo-Json
} finally {
 if ($updaterProcess -and -not $updaterProcess.HasExited) { Stop-Process -Id $updaterProcess.Id; $updaterProcess.WaitForExit(10000) | Out-Null }
 if ($hostProcess -and -not $hostProcess.HasExited) { Stop-Process -Id $hostProcess.Id; $hostProcess.WaitForExit(10000) | Out-Null }
 # Retain private evidence; no recursive deletion or installed-work mutation.
}
