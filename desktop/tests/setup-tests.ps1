#requires -Version 7.0
param([string]$CodexExecutable = '', [switch]$SkipCodexRegistration)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot '..\Management-Setup.Common.ps1')
$root = Join-Path ([IO.Path]::GetTempPath()) ('tendril-setup-test-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $root | Out-Null
$endpoint = Join-Path $root 'endpoint config.json'
$supervisor = Join-Path $root 'supervisor.json'
[IO.File]::WriteAllText($endpoint,'{"broker":"127.0.0.1:9443"}')
[IO.File]::WriteAllText($supervisor,(@{endpoint_config=$endpoint} | ConvertTo-Json))
function Check([bool]$Condition,[string]$Message) { if (-not $Condition) { throw $Message } }
Check ((Resolve-TendrilEndpointConfig '' ('"C:\Program Files\Tendril\tendril-updater.exe" -service -config "' + $supervisor + '"') '') -ceq $endpoint) 'Supervisor discovery failed'
Check ((Resolve-TendrilEndpointConfig $endpoint 'not a command' '') -ceq $endpoint) 'Explicit discovery failed'
Check ((Resolve-TendrilEndpointConfig '' '' $endpoint) -ceq $endpoint) 'Default discovery failed'
$rejected = $false
try { $null=Resolve-TendrilEndpointConfig '' 'invalid service command' $endpoint } catch { $rejected=$true }
Check $rejected 'Malformed service command was accepted'

function Check-SanitizedProcessError([string]$ChildError, [string]$Expected) {
    $pwsh = Get-Command pwsh -CommandType Application -ErrorAction Stop | Select-Object -First 1 -ExpandProperty Source
    # The test marker verifies that arbitrary child output is never echoed.
    $encoded = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes("[Console]::Error.WriteLine('$ChildError'); exit 1"))
    $message = ''
    try { $null = Invoke-TendrilSetupProcess $pwsh @('-NoProfile','-NonInteractive','-EncodedCommand',$encoded) } catch { $message = $_.Exception.Message }
    Check ($message.Contains($Expected)) ('Missing setup diagnostic: ' + $Expected)
    Check (-not $message.Contains('sensitive-marker')) 'Arbitrary process output was exposed'
}
Check-SanitizedProcessError 'CONTROLLER_LINKLOCAL_ONLY sensitive-marker' 'CONTROLLER_LINKLOCAL_ONLY:'
Check-SanitizedProcessError 'CONTROLLER_ADDRESS_REJECTED sensitive-marker' 'CONTROLLER_ADDRESS_REJECTED:'
Check-SanitizedProcessError 'unrelated sensitive-marker' 'Setup step failed:'

if ($SkipCodexRegistration) { Write-Output 'Setup discovery checks passed; Codex CLI registration was not tested.'; return }

if (-not $CodexExecutable) { $CodexExecutable = (Get-Command codex -CommandType Application -ErrorAction Stop).Source }
$previousCodexHome = [Environment]::GetEnvironmentVariable('CODEX_HOME','Process')
$testHome = Join-Path $root 'codex'
New-Item -ItemType Directory -Path $testHome | Out-Null
$config = Join-Path $testHome 'config.toml'
$initial = @'
# An unrelated comment must survive registration.
model = "fixture-model"
[features]
fixture_feature = false
[mcp_servers.other]
command = "other-server"
args = ["literal argument"]
[mcp_servers.tendril]
enabled = false
command = "old-bridge"
args = ["old"]
'@
[IO.File]::WriteAllText($config,$initial,[Text.UTF8Encoding]::new($false))
try {
    # Isolate the actual installed CLI; never modify the current user's config.
    [Environment]::SetEnvironmentVariable('CODEX_HOME',$testHome,'Process')
    $mcp = Join-Path $root 'program with spaces\tendril-mcp.exe'
    $client = Join-Path $root 'operator\client.json'
    Register-TendrilCodex $CodexExecutable $mcp $client
    $saved = [IO.File]::ReadAllText($config)
    foreach ($text in @('# An unrelated comment must survive registration.','model = "fixture-model"','fixture_feature = false','[mcp_servers.other]','command = "other-server"','args = ["literal argument"]')) {
        Check ($saved.Contains($text)) ('Registration lost unrelated configuration: ' + $text)
    }
    Register-TendrilCodex $CodexExecutable $mcp $client
    Check ([IO.File]::ReadAllText($config) -ceq $saved) 'Repeat registration changed config'
    Write-Output 'Setup discovery and actual Codex config merge/repeat checks passed in an isolated profile.'
} finally {
    [Environment]::SetEnvironmentVariable('CODEX_HOME',$previousCodexHome,'Process')
}
