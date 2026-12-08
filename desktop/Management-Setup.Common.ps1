# Sourced helpers; no network calls or modifications at load time.
function Resolve-TendrilEndpointConfig([string]$ExplicitPath, [string]$ServiceCommandLine, [string]$DefaultPath) {
    if ($ExplicitPath) { $candidate = $ExplicitPath }
    elseif ($ServiceCommandLine) {
        $match = [regex]::Match($ServiceCommandLine, '(?i)(?:^|\s)-config\s+(?:"([^"]+)"|([^\s"]+))')
        if (-not $match.Success) { throw 'Installed endpoint service has no recognizable config argument; select -EndpointConfig explicitly.' }
        $candidate = if ($match.Groups[1].Success) { $match.Groups[1].Value } else { $match.Groups[2].Value }
    } else { $candidate = $DefaultPath }
    if (-not [IO.Path]::IsPathRooted($candidate)) { throw 'Endpoint configuration must be absolute.' }
    $config = [IO.File]::ReadAllText($candidate) | ConvertFrom-Json
    if ($config.PSObject.Properties.Name -contains 'endpoint_config') { $candidate = [string]$config.endpoint_config }
    if (-not [IO.Path]::IsPathRooted($candidate)) { throw 'Supervisor endpoint configuration must be absolute.' }
    if (-not (Test-Path -LiteralPath $candidate -PathType Leaf)) { throw 'Installed endpoint configuration is missing.' }
    return [IO.Path]::GetFullPath($candidate)
}

function Invoke-TendrilSetupProcess([string]$Executable, [string[]]$Arguments) {
    # PowerShell 7's ArgumentList preserves literal arguments without shell
    # quoting. No shell, terminal, inherited stdin or visible console is used.
    $psi = [Diagnostics.ProcessStartInfo]::new()
    $psi.FileName = $Executable
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    foreach ($arg in $Arguments) { $psi.ArgumentList.Add($arg) }
    $p = [Diagnostics.Process]::new()
    $p.StartInfo = $psi
    try {
        if (-not $p.Start()) { throw 'Setup child process failed to start.' }
        $stdout = $p.StandardOutput.ReadToEndAsync()
        $stderr = $p.StandardError.ReadToEndAsync()
        $p.WaitForExit()
        $result = $stdout.GetAwaiter().GetResult()
        $errorText = $stderr.GetAwaiter().GetResult()
        if ($p.ExitCode -ne 0) {
            # Never echo arbitrary child output or credential-containing config.
            if ($errorText.Contains('MANAGEMENT_NOT_AUTHORIZED')) { throw 'MANAGEMENT_NOT_AUTHORIZED: authorize management pairing for this exact endpoint on its controller, then repeat setup.' }
            if ($errorText.Contains('Unimplemented')) { throw 'CONTROLLER_UPDATE_REQUIRED: the installed controller does not support native management pairing.' }
            if ($errorText.Contains('CONTROLLER_LINKLOCAL_ONLY')) { throw 'CONTROLLER_LINKLOCAL_ONLY: the controller resolves only to IPv6 link-local addresses. Configure a private IPv4 or loopback address and repeat setup.' }
            if ($errorText.Contains('CONTROLLER_ADDRESS_REJECTED')) { throw 'CONTROLLER_ADDRESS_REJECTED: the controller resolves to a disallowed address. Check the controller hostname resolves only to private IPv4 or loopback addresses, plus any IPv6 link-local addresses.' }
            throw ('Setup step failed: ' + [IO.Path]::GetFileName($Executable) + ' (exit ' + $p.ExitCode + '). Check permissions, controller reachability and the setup guide; no credential output was printed.')
        }
        return $result
    } finally { $p.Dispose() }
}

function Register-TendrilCodex([string]$CodexExecutable, [string]$McpExecutable, [string]$ClientConfig) {
    # Let the installed harness parse and merge its own TOML. Do not implement
    # a regex TOML rewriter or replace an operator's complete configuration.
    $null = Invoke-TendrilSetupProcess $CodexExecutable @('mcp','add','tendril','--',$McpExecutable,'-config',$ClientConfig)
    $saved = Invoke-TendrilSetupProcess $CodexExecutable @('mcp','get','tendril','--json') | ConvertFrom-Json
    if ($saved.enabled -eq $false -or $saved.transport.type -ne 'stdio' -or $saved.transport.command -cne $McpExecutable -or
        $saved.transport.args.Count -ne 2 -or $saved.transport.args[0] -cne '-config' -or $saved.transport.args[1] -cne $ClientConfig) {
        throw 'Codex did not retain the intended Tendril stdio configuration.'
    }
}
