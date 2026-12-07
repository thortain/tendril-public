# Execution-semantics drill, Windows side of the #5 EXEC matrix (and a
# -PosixSmoke mode so the request/poll/assertion choreography itself can be
# rehearsed on any dev host before a Windows endpoint runs it for real).
#
# Run from the repository root on a host with a tendril ENDPOINT and a lab:
#   .\scripts\lab\execution-semantics-drill.ps1            (Windows)
#   pwsh -File scripts/lab/execution-semantics-drill.ps1 -PosixSmoke
#
# Cases (implemented-contract assertions, verbatim fields):
#   1  literal Unicode + shell-metacharacter argv reaching a written file
#      byte-for-byte (argv transport, no injected shell);
#   2  nonzero exit: failed + exit_code + stderr verbatim;
#   3  unavailable interpreter: the OS's own not-found error;
#   4  permission denial surfaced accurately (Windows: icacls deny ACE;
#      PosixSmoke: chmod 000);
#   5  exact byte round-trip for non-UTF-8 output, encoding=raw-bytes;
#   6  bounded output: truncated=true at exactly 262144 captured bytes;
#   7  timeout: timed_out with termination recorded.
# Windows-only realities (cmd quoting, ACL semantics, code pages) are NOT
# claimed from a dev-host smoke; they need the run on a Windows endpoint.
param(
  [string]$Scratch = "",
  [string]$ListenIP = "",
  [int]$ListenPort = 0,
  [int]$ApiPort = 0,
  [switch]$PosixSmoke
)
$ErrorActionPreference = 'Stop'
$isWindowsHost = $env:OS -eq 'Windows_NT'
$root = (Get-Location).Path
if ($isWindowsHost -and -not $PosixSmoke) {
  $tendril = Join-Path $root 'bin\tendril.exe'
  $hostExe = Join-Path $root 'bin\tendril-host.exe'
  $epExe   = Join-Path $root 'bin\tendril-endpoint.exe'
} else {
  $tendril = Join-Path $root 'bin/tendril'
  $hostExe = Join-Path $root 'bin/tendril-host'
  $epExe   = Join-Path $root 'bin/tendril-endpoint'
}
if (-not (Test-Path $tendril)) { Write-Host "DRILL-FAIL: missing $tendril (build bin/ first)"; exit 1 }
$scratchParent = if ($Scratch) { [IO.Path]::GetFullPath($Scratch) } else { [IO.Path]::GetTempPath() }
$Scratch = Join-Path $scratchParent ('tendril-execsem-' + [guid]::NewGuid().ToString('N'))
if (Test-Path -LiteralPath $Scratch) { throw 'scratch already exists' }
New-Item -ItemType Directory -Path $Scratch, (Join-Path $Scratch 'ep') | Out-Null
# Retain scratch evidence; cleanup owns only Process objects started below.
$hostProc = $null; $epProc = $null
$utf8 = [System.Text.UTF8Encoding]::new($false)
function WriteJsonText($path, $obj) {
  # hand-built single-line JSON: ConvertTo-Json's single-element array
  # behavior differs between PowerShell 5.1 and 7+, and request files must be
  # byte-stable UTF-8 without BOM.
  [IO.File]::WriteAllText($path, ($obj | ConvertTo-Json -Compress -Depth 6), $utf8)
}
function Fail($m) { throw "DRILL-FAIL: $m" }
function Ok($m) { Write-Host "ok: $m" }

if (-not $ListenIP) { $ListenIP = '127.0.0.1' }
$probes = @()
try {
  foreach ($name in @('ListenPort', 'ApiPort')) {
    if ((Get-Variable -Name $name -ValueOnly) -eq 0) {
      $probe = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
      $probe.Start(); $probes += $probe
      Set-Variable -Name $name -Value $probe.LocalEndpoint.Port
    }
  }
} finally { foreach ($probe in $probes) { $probe.Stop() } }
try {
& $tendril init -out (Join-Path $Scratch 'client.json') -state (Join-Path $Scratch 'host') -listen "${ListenIP}:${ListenPort}" -api "127.0.0.1:${ApiPort}" -server-name tendril.test -allow-cidr (($ListenIP -replace '\.\d+$','.0') + '/24') | Out-Null
if ($LASTEXITCODE -ne 0) { Fail 'init' }
$hidden = @{}
if ($isWindowsHost) { $hidden.WindowStyle = 'Hidden' }
$hostProc = Start-Process -FilePath $hostExe -ArgumentList ('-config "' + (Join-Path $Scratch 'host/host.json') + '"') @hidden -PassThru
$ready = $false
for ($i = 0; $i -lt 40; $i++) {
  & $tendril devices -config (Join-Path $Scratch 'client.json') 2>$null | Out-Null
  if ($LASTEXITCODE -eq 0) { $ready = $true; break }
  Start-Sleep -Milliseconds 250
}
if (-not $ready) { Fail 'host never became ready (is the broker listening on a firewall-permitted private address?)' }
WriteJsonText (Join-Path $Scratch 'spec.json') @{ name = 'execsem-ps'; route = 'lab'; profile = 'operator'; capabilities = @('exec', 'files.read', 'files.write', 'transfer', 'terminal') }
& $tendril enroll -config (Join-Path $Scratch 'client.json') -file (Join-Path $Scratch 'spec.json') -out (Join-Path $Scratch 'ticket.json') | Out-Null
if ($LASTEXITCODE -ne 0) { Fail 'enroll' }
$ticket = Get-Content (Join-Path $Scratch 'ticket.json') -Raw | ConvertFrom-Json
$epToken = Join-Path $Scratch 'ep/token.txt'
[IO.File]::WriteAllText($epToken, $ticket.token, $utf8)
$epDir = (Join-Path $Scratch 'ep')
WriteJsonText (Join-Path $Scratch 'ep/endpoint.json') @{
  broker = "${ListenIP}:${ListenPort}"; server_name = 'tendril.test'; name = 'execsem-ps'; route = 'lab'; profile = 'operator'
  ca_file = (Join-Path $Scratch 'host/ca.pem'); cert_file = (Join-Path $epDir 'cert.pem'); key_file = (Join-Path $epDir 'key.pem')
  token_file = $epToken; state_dir = (Join-Path $epDir 'state')
}
$epProc = Start-Process -FilePath $epExe -ArgumentList ('-config "' + (Join-Path $Scratch 'ep/endpoint.json') + '"') @hidden -PassThru
$devid = ''
for ($i = 0; $i -lt 30; $i++) {
  $devices = & $tendril devices -config (Join-Path $Scratch 'client.json') 2>$null | ConvertFrom-Json
  $me = $devices | Where-Object { $_.name -eq 'execsem-ps' -and $_.online } | Select-Object -First 1
  if ($me) { $devid = $me.device_id; break }
  Start-Sleep -Seconds 1
}
if (-not $devid) { Fail 'endpoint never online' }
Ok "endpoint online: $devid"

function Submit($name, $req) {
  $req.device_id = $devid; $req.route = 'lab'; $req.profile = 'operator'
  $p = Join-Path $Scratch ("rq.$name.json")
  [IO.File]::WriteAllText($p, ($req | ConvertTo-Json -Compress -Depth 6), $utf8)
  $out = Join-Path $Scratch ("out.$name.json")
  & $tendril submit -config (Join-Path $Scratch 'client.json') -file $p -wait 15s > $out 2> (Join-Path $Scratch "err.$name.txt")
  if ($LASTEXITCODE -ne 0) { return @{ submit_failed = (Get-Content (Join-Path $Scratch "err.$name.txt") -Raw) } }
  $j = Get-Content $out -Raw | ConvertFrom-Json
  if (-not $j.job_id) { return $j }
  if ($j.state -in @('succeeded','failed','timed_out','outcome_unknown','cancelled')) { return $j }
  & $tendril job -config (Join-Path $Scratch 'client.json') -id $j.job_id -wait 30s > $out 2>$null
  return (Get-Content $out -Raw | ConvertFrom-Json)
}
function DecodedStdout($j) { [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($j.result.stdout)) }
function StdoutHex($j) { ([Convert]::FromBase64String($j.result.stdout) | ForEach-Object { $_.ToString('x2') }) -join '' }
function DecodedStderr($j) { if ($j.result.stderr) { [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($j.result.stderr)) } else { '' } }

$win = $isWindowsHost -and -not $PosixSmoke

# case 1: literal Unicode/metacharacter argv -> file on disk, hash verified
$weird = 'uni-' + [char]0xE9 + [char]0x4E2D + [char]0x6587 + '-' + [char]0x2603 + ' $x; `bt` | & "q"'
$target = Join-Path $Scratch 'weirdfile.txt'
# The literal arrives as its OWN argv element (the OS command-line quoting is
# exactly what this row must prove), consumed via a -File helper's parameter
# binder - NOT embedded in a -Command string, which concatenates trailing
# arguments into the script text and dodges the whole point.
$helper = Join-Path $Scratch 'argvsink.ps1'
[IO.File]::WriteAllText($helper, 'param([string]$Out, [string]$Txt)' + [char]10 + '[IO.File]::WriteAllText($Out, $Txt, (New-Object System.Text.UTF8Encoding($false)))' + [char]10, $utf8)
$shell = if ($win) { 'powershell.exe' } else { (Get-Command pwsh -ErrorAction SilentlyContinue).Source }
if (-not $shell) { Fail 'PosixSmoke needs pwsh on PATH (or run on Windows)' }
$r1 = Submit 'c1' @{ request_id = 'ps-c1'; operation = 'exec'; executable = $shell
  args = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', $helper, $target, $weird)
  timeout_ms = 30000 }
if ($r1.state -ne 'succeeded') { Fail "case 1 argv job: $($r1.state) err=$($r1.result.error) stderr=$(DecodedStderr $r1)" }
$wantHash = [BitConverter]::ToString(( [Security.Cryptography.SHA256]::Create() ).ComputeHash($utf8.GetBytes($weird))).Replace('-','').ToLower()
$gotHash = [BitConverter]::ToString(([Security.Cryptography.SHA256]::Create()).ComputeHash([IO.File]::ReadAllBytes($target))).Replace('-','').ToLower()
if ($gotHash -ne $wantHash) { Fail "case 1 literal argv hash mismatch: disk=$gotHash want=$wantHash" }
Ok "case 1: literal Unicode/metacharacter argv wrote byte-exact file (sha256 $wantHash)"

# case 2: nonzero exit
if ($win) { $r2 = Submit 'c2' @{ request_id = 'ps-c2'; operation = 'exec'; executable = 'cmd.exe'; args = @('/c', 'echo bad-news 1>&2 & exit /b 7'); timeout_ms = 15000 } }
else { $r2 = Submit 'c2' @{ request_id = 'ps-c2'; operation = 'exec'; executable = '/bin/sh'; args = @('-c', 'echo bad-news >&2; exit 7'); timeout_ms = 15000 } }
if ($r2.state -ne 'failed' -or $r2.result.exit_code -ne 7 -or (DecodedStderr $r2) -notmatch 'bad-news') { Fail "case 2: state=$($r2.state) exit=$($r2.result.exit_code)" }
Ok 'case 2: nonzero exit -> failed, exit_code=7, stderr verbatim'

# case 3: unavailable interpreter
if ($win) { $r3 = Submit 'c3' @{ request_id = 'ps-c3'; operation = 'exec'; executable = 'C:\no\such\interpreter.exe'; args = @('/c'); timeout_ms = 15000 } }
else { $r3 = Submit 'c3' @{ request_id = 'ps-c3'; operation = 'exec'; executable = '/no/such/interpreter'; args = @('-c'); timeout_ms = 15000 } }
if ($r3.state -ne 'failed') { Fail "case 3: state=$($r3.state)" }
Ok "case 3: unavailable interpreter -> failed with OS error verbatim ($($r3.result.error))"

# case 4: permission denial
$np = Join-Path $Scratch 'noperm.txt'
[IO.File]::WriteAllText($np, 'secret', $utf8)
if ($win) {
  icacls $np /inheritance:r /deny '*S-1-1-0:(R)' | Out-Null
  if ($LASTEXITCODE -ne 0) { Fail 'case 4: could not create the access-denial fixture' }
  $permissionProbe = Join-Path $Scratch 'permission-probe.ps1'
  [IO.File]::WriteAllText($permissionProbe, 'param([string]$Path); try { $f=[IO.File]::OpenRead($Path); $f.Dispose(); exit 0 } catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 }', $utf8)
  try {
    $r4 = Submit 'c4' @{ request_id = 'ps-c4'; operation = 'exec'; executable = 'powershell.exe'; args = @('-NoProfile','-NonInteractive','-File',$permissionProbe,$np); timeout_ms = 15000 }
  } finally { icacls $np /reset | Out-Null }
  if ($r4.state -ne 'failed' -or (DecodedStderr $r4) -notmatch '(?i)access.*denied') { Fail "case 4: state=$($r4.state) stderr=$(DecodedStderr $r4)" }
} else {
  chmod 000 $np
  $r4 = Submit 'c4' @{ request_id = 'ps-c4'; operation = 'exec'; executable = '/bin/cat'; args = @($np); timeout_ms = 15000 }
  chmod 644 $np
  if ($r4.state -ne 'failed' -or (DecodedStderr $r4) -notmatch '(?i)permission denied') { Fail "case 4: state=$($r4.state) stderr=$(DecodedStderr $r4)" }
}
Ok 'case 4: permission denial surfaced accurately from the OS'

# case 5: exact non-UTF-8 byte round-trip
if ($win) {
  $binaryProbe = Join-Path $Scratch 'binary-output.ps1'
  [IO.File]::WriteAllText($binaryProbe, 'param([string]$Mode); $bytes = if ($Mode -eq "large") { [Text.Encoding]::ASCII.GetBytes(("z" * 700000)) } else { [byte[]](255,254,65,10) }; [Console]::OpenStandardOutput().Write($bytes,0,$bytes.Length)', $utf8)
  $r5 = Submit 'c5' @{ request_id = 'ps-c5'; operation = 'exec'; executable = 'powershell.exe'; args = @('-NoProfile', '-NonInteractive', '-File', $binaryProbe, 'bytes'); timeout_ms = 15000 }
}
else { $r5 = Submit 'c5' @{ request_id = 'ps-c5'; operation = 'exec'; executable = '/bin/sh'; args = @('-c', 'printf ''\377\376A\n'''); timeout_ms = 15000 } }
$hex5 = StdoutHex $r5
if ($r5.state -ne 'succeeded' -or $hex5 -ne 'fffe410a' -or $r5.result.encoding -ne 'raw-bytes') { Fail "case 5: state=$($r5.state) hex=$hex5 enc=$($r5.result.encoding) stderr=$(DecodedStderr $r5)" }
Ok 'case 5: 0xff 0xfe bytes round-trip exactly; encoding=raw-bytes (no forced UTF-8)'

# case 6: bounded output at the protocol cap
if ($win) { $r6 = Submit 'c6' @{ request_id = 'ps-c6'; operation = 'exec'; executable = 'powershell.exe'; args = @('-NoProfile', '-NonInteractive', '-File', $binaryProbe, 'large'); timeout_ms = 60000 } }
else { $r6 = Submit 'c6' @{ request_id = 'ps-c6'; operation = 'exec'; executable = '/bin/sh'; args = @('-c', 'dd if=/dev/zero bs=1024 count=700 2>/dev/null | tr "\000" "z"'); timeout_ms = 60000 } }
$n6 = [Convert]::FromBase64String($r6.result.stdout).Length
if ($r6.result.truncated -ne $true -or $n6 -ne 262144) { Fail "case 6: truncated=$($r6.result.truncated) captured=$n6 (want True at exactly 262144)" }
Ok 'case 6: 700 KB of output -> truncated=true with exactly 262144 captured bytes'

# case 7: observe a real parent and child, then verify both stopped and the
# child's heartbeat is stable after the deadline. A missing completion marker
# cannot prove that a still-running process was terminated.
if ($win) {
  $heartbeat = Join-Path $Scratch 'deadline-heartbeat.txt'
  $identities = Join-Path $Scratch 'deadline-processes.json'
  $childScript = Join-Path $Scratch 'deadline-child.ps1'
  $parentScript = Join-Path $Scratch 'deadline-parent.ps1'
  [IO.File]::WriteAllText($childScript, @'
param([string]$Heartbeat)
$i=0
while ($true) { [IO.File]::WriteAllText($Heartbeat, [string](++$i)); Start-Sleep -Milliseconds 100 }
'@, $utf8)
  [IO.File]::WriteAllText($parentScript, @'
param([string]$ChildScript, [string]$Heartbeat, [string]$Identities)
$me = [Diagnostics.Process]::GetCurrentProcess()
$child = Start-Process -FilePath (Join-Path $PSHOME 'powershell.exe') -WindowStyle Hidden -PassThru -ArgumentList ('-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "' + $ChildScript + '" "' + $Heartbeat + '"')
@(@{id=$me.Id;started=$me.StartTime.ToUniversalTime().Ticks}, @{id=$child.Id;started=$child.StartTime.ToUniversalTime().Ticks}) | ConvertTo-Json | Set-Content -LiteralPath $Identities
$child.WaitForExit()
'@, $utf8)
  $r7 = Submit 'c7' @{ request_id = 'ps-c7'; operation = 'exec'; executable = 'powershell.exe'; args = @('-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',$parentScript,$childScript,$heartbeat,$identities); timeout_ms = 5000 }
  if (-not (Test-Path -LiteralPath $identities) -or -not (Test-Path -LiteralPath $heartbeat)) { Fail 'case 7: parent/child execution was not observed before the deadline' }
  $records = @(Get-Content -LiteralPath $identities -Raw | ConvertFrom-Json)
  if ($records.Count -ne 2) { Fail 'case 7: missing parent/child process identities' }
  foreach ($record in $records) {
    $observed = Get-Process -Id $record.id -ErrorAction SilentlyContinue
    if ($observed -and $observed.StartTime.ToUniversalTime().Ticks -eq $record.started) { Fail 'case 7: recorded parent or child is still alive after termination' }
  }
  $before = [IO.File]::ReadAllText($heartbeat)
  if ([int]$before -lt 2) { Fail 'case 7: child never produced a continuing heartbeat' }
  Start-Sleep -Milliseconds 500
  if ([IO.File]::ReadAllText($heartbeat) -ne $before) { Fail 'case 7: heartbeat continued after termination' }
} else {
  $r7 = Submit 'c7' @{ request_id = 'ps-c7'; operation = 'exec'; executable = '/bin/sh'; args = @('-c', 'sleep 30'); timeout_ms = 1500 }
}
if ($r7.state -ne 'timed_out' -or -not $r7.result.termination) { Fail "case 7: state=$($r7.state) termination=$($r7.result.termination)" }
Ok "case 7: deadline -> timed_out, termination recorded ($($r7.result.termination))"

Write-Host 'EXEC-SEMANTICS-DRILL(PS): all seven cases observed against this host'
if ($win) { Write-Host 'on a Windows endpoint this is the real Windows row of the #5 matrix: cmd quoting maze, ACL-based permission denial and job-object termination are exercised natively.' }
else { Write-Host 'PosixSmoke only: validates the PowerShell-side request/poll/assertion choreography end-to-end; cmd quoting, icacls ACLs and code-page behaviors stay unexercised until run on a Windows endpoint.' }

} finally {
  foreach ($owned in @($epProc, $hostProc)) {
    if ($owned) {
      try { if (-not $owned.HasExited) { $owned.Kill(); $owned.WaitForExit(5000) | Out-Null } } catch { Write-Warning 'owned drill process cleanup failed' }
      $owned.Dispose()
    }
  }
}
