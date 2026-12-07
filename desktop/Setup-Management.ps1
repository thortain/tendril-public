#requires -Version 7.0
param(
    [string]$EndpointConfig = '',
    [string]$PackageDirectory = $PSScriptRoot,
    [ValidateSet('Codex','Bundle')][string]$Harness = 'Codex',
    [string]$CodexExecutable = '',
    [string]$StateDirectory = (Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Tendril\Operator'),
    [string]$InstallRoot = (Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Programs\Tendril Management'),
    [string]$SettingsDirectory = (Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Tendril\Management'),
    [switch]$NoShortcuts,
    [switch]$NoRegistration
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Management-Setup.Common.ps1')
if (-not $IsWindows) { throw 'This installer supplies the Windows desktop console. Use the native CLI and MCP bundle on other platforms.' }
if ($Harness -eq 'Codex' -and -not $CodexExecutable) { $CodexExecutable = (Get-Command codex -CommandType Application -ErrorAction Stop).Source }
$service = Get-CimInstance Win32_Service -Filter "Name='TendrilEndpoint'"
if ($EndpointConfig -and $service) {
    try { if ((Resolve-TendrilEndpointConfig '' $service.PathName '') -ine [IO.Path]::GetFullPath($EndpointConfig)) { $service = $null } }
    catch { $service = $null }
}
$EndpointConfig = Resolve-TendrilEndpointConfig $EndpointConfig $service.PathName (Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Tendril\endpoint.json')
$package = [IO.File]::ReadAllText((Join-Path $PackageDirectory 'package.json')) | ConvertFrom-Json
if ($package.Product -cne 'Tendril Management' -or $package.Version -cnotmatch '^0\.1\.0-preview\.[0-9]+$') { throw 'Unexpected management package.' }
if ('native-management-bootstrap-v1' -cnotin @($package.Features)) { throw 'This package does not support management bootstrap.' }
# The package must come from the selected trusted release/build; these hashes
# detect damaged/mixed files, not publisher authenticity.
foreach ($file in $package.Files) {
    $path = [IO.Path]::GetFullPath((Join-Path $PackageDirectory $file.Path))
    if (-not $path.StartsWith(([IO.Path]::GetFullPath($PackageDirectory).TrimEnd('\') + '\'), [StringComparison]::OrdinalIgnoreCase)) { throw 'Package path escapes its directory.' }
    if ((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ine $file.SHA256) { throw 'Package hash mismatch.' }
}
foreach ($required in @('tendril.exe','tendril-mcp.exe','tendril-dashboard.exe','Tendril.Management.exe','Install-Management.ps1')) {
    if ($required -cnotin @($package.Files.Path)) { throw ('Required packaged component missing: ' + $required) }
}
$cli = Join-Path $PackageDirectory 'tendril.exe'
$discovery = Invoke-TendrilSetupProcess $cli @('management','discover','-endpoint-config',$EndpointConfig) | ConvertFrom-Json
$paired = Invoke-TendrilSetupProcess $cli @('management','pair','-endpoint-config',$EndpointConfig,'-state',$StateDirectory) | ConvertFrom-Json
$installed = & (Join-Path $PackageDirectory 'Install-Management.ps1') -PackageDirectory $PackageDirectory -ClientConfig $paired.client_config -InstallRoot $InstallRoot -SettingsDirectory $SettingsDirectory -NoShortcuts:$NoShortcuts -NoRegistration:$NoRegistration
$directory = [IO.Path]::GetDirectoryName($installed.Executable)
$cli = Join-Path $directory 'tendril.exe'
$mcp = Join-Path $directory 'tendril-mcp.exe'
$verification = Invoke-TendrilSetupProcess $cli @('management','verify','-mcp',$mcp,'-config',$paired.client_config,'-device',$discovery.device_id,'-route',$discovery.route) | ConvertFrom-Json
if ($Harness -eq 'Codex') { Register-TendrilCodex $CodexExecutable $mcp $paired.client_config }
else {
    $bundle = Join-Path $StateDirectory ('integration-' + $package.Version)
    if (-not (Test-Path -LiteralPath $bundle)) {
        $null = Invoke-TendrilSetupProcess $mcp @('-config',$paired.client_config,'-export-integration',$bundle)
    }
    $saved = [IO.File]::ReadAllText((Join-Path $bundle 'connection.json')) | ConvertFrom-Json
    if ($saved.server.command -cne $mcp -or $saved.server.args.Count -ne 2 -or $saved.server.args[0] -cne '-config' -or $saved.server.args[1] -cne $paired.client_config) { throw 'Existing integration bundle does not match this setup; it was preserved.' }
}
if (-not $verification.local_endpoint_online) { Write-Warning 'Management is connected, but the local endpoint is offline. Do not claim local command execution is working.' }
[pscustomobject]@{
    ManagementInstalled = $true; McpVerified = $verification.mcp_verified; Harness = $Harness
    LocalEndpointOnline = $verification.local_endpoint_online; LocalServiceState = $service.State
    Console = $installed.Executable; ClientConfig = $paired.client_config
    HarnessReconnectRequired = ($Harness -eq 'Codex'); RebootRequired = $false
}
