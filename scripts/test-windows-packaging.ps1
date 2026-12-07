param(
    [string]$GuiBinary = (Join-Path $PSScriptRoot '../bin/tendril-tray.exe'),
    [string]$ConsoleBinary = (Join-Path $PSScriptRoot '../bin/tendril.exe'),
    [string]$EndpointBinary = (Join-Path $PSScriptRoot '../bin/tendril-endpoint.exe'),
    [string]$ExpectedVersion = ''
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'lab/windows-background-common.ps1')

# A trailing newline must not slip through end-of-line regex matching and
# become linker syntax. Validation must happen before invoking the toolchain.
$rejected = $false
try { & (Join-Path $PSScriptRoot 'build-windows.ps1') -Version "1.2.3`n" -GoExecutable '__must_not_execute_invalid_stamp__' }
catch {
    if ($_.Exception.Message -notlike 'Version must be a *') { throw }
    $rejected = $true
}
if (-not $rejected) { throw 'Version accepted a trailing newline' }

# Exercise the installer guard against actual build outputs, not invented PE
# bytes which merely duplicate the parser's assumptions.
Assert-TendrilGuiExecutable $GuiBinary
$rejected = $false
try { Assert-TendrilGuiExecutable $ConsoleBinary }
catch {
    if ($_.Exception.Message -notlike 'A GUI-subsystem executable is required*') { throw }
    $rejected = $true
}
if (-not $rejected) { throw 'Console executable was accepted for background installation' }

# A corrupt/truncated upload must fail before installation, with the input
# handle released so an operator can replace the file after the failure.
$truncated = [IO.Path]::GetTempFileName()
try {
    $source = [IO.File]::OpenRead($GuiBinary)
    try {
        $header = New-Object byte[] 64
        if ($source.Read($header, 0, $header.Length) -ne $header.Length) { throw 'GUI fixture has no DOS header' }
    }
    finally { $source.Dispose() }
    [IO.File]::WriteAllBytes($truncated, $header)
    $rejected = $false
    try { Assert-TendrilGuiExecutable $truncated }
    catch {
        if ($_.Exception.Message -notlike 'Invalid Windows executable:*') { throw }
        $rejected = $true
    }
    if (-not $rejected) { throw 'Truncated executable was accepted for background installation' }
}
finally { Remove-Item -LiteralPath $truncated -Force }
Write-Output 'Windows packaging guard accepted the GUI build and rejected console and truncated executables.'

if ($ExpectedVersion) {
    # Exercise version output through inherited pipes for both subsystems.
    # This must not enroll, start a service or contact a broker.
    function Read-Version([string]$Binary, [string]$Argument) {
        $info = New-Object Diagnostics.ProcessStartInfo
        $info.FileName = (Resolve-Path -LiteralPath $Binary).Path
        $info.Arguments = $Argument
        $info.UseShellExecute = $false
        $info.CreateNoWindow = $true
        $info.RedirectStandardOutput = $true
        $info.RedirectStandardError = $true
        $process = New-Object Diagnostics.Process
        $process.StartInfo = $info
        try {
            if (-not $process.Start()) { throw 'Version process did not start' }
            $output = $process.StandardOutput.ReadToEndAsync()
            $errors = $process.StandardError.ReadToEndAsync()
            if (-not $process.WaitForExit(10000)) { $process.Kill(); throw 'Version process timed out' }
            if ($process.ExitCode -ne 0) { throw ('Version process failed: ' + $errors.Result) }
            return $output.Result.Trim()
        }
        finally { $process.Dispose() }
    }
    Assert-TendrilGuiExecutable $EndpointBinary
    if ((Read-Version $EndpointBinary '-version') -cne $ExpectedVersion) { throw 'GUI endpoint version stamp differs from the requested build' }
    if (-not (Read-Version $ConsoleBinary 'version').StartsWith($ExpectedVersion + ' (wire protocol ', [StringComparison]::Ordinal)) { throw 'Console CLI version stamp differs from the requested build' }
    Write-Output 'GUI endpoint and console CLI reported the requested version through captured stdout.'
}
