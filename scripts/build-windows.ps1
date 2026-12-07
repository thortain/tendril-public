param(
    [string]$GoExecutable = 'go',
    [ValidateSet('amd64', 'arm64')][string]$Architecture = 'amd64',
    [ValidateSet('tendril-host', 'tendril-endpoint', 'tendril-updater', 'tendril-mcp', 'tendril-dashboard', 'tendril-tray', 'tendril', 'tendril-enroll-csr')]
    [string[]]$Command = @('tendril-host', 'tendril-endpoint', 'tendril-updater', 'tendril-mcp', 'tendril-dashboard', 'tendril-tray', 'tendril', 'tendril-enroll-csr'),
    [string]$OutputDirectory = '',
    [string]$Version = ''
)
$ErrorActionPreference = 'Stop'
# Keep the stamp one linker token; never let it supply additional -ldflags.
if ($PSBoundParameters.ContainsKey('Version') -and $Version -cnotmatch '\A[A-Za-z0-9][A-Za-z0-9.+_-]{0,127}\z') {
    throw 'Version must be a 1-128 character ASCII release identifier using letters, digits, dots, plus, underscore or hyphen, beginning with a letter or digit'
}
$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
. (Join-Path $PSScriptRoot 'lab/windows-background-common.ps1')
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $repoRoot 'bin' }
$outputRoot = [IO.Path]::GetFullPath($OutputDirectory)
New-Item -ItemType Directory -Path $outputRoot -Force | Out-Null
$background = @('tendril-host', 'tendril-endpoint', 'tendril-updater', 'tendril-mcp', 'tendril-dashboard', 'tendril-tray')
$saved = @{}
foreach ($name in @('GOOS', 'GOARCH', 'CGO_ENABLED')) {
    $saved[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}
Push-Location $repoRoot
try {
    # Generate resources with the native toolchain before cross-compiling.
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $resourceVersion = if ($Version) { $Version } else { '0.1.0-dev' }
    & $GoExecutable run ./tools/brandassets -resources -arch $Architecture -version $resourceVersion
    if ($LASTEXITCODE -ne 0) { throw 'Windows branding resource generation failed' }
    $env:GOARCH = $Architecture
    $env:CGO_ENABLED = '0'
    foreach ($name in $Command) {
        $output = Join-Path $outputRoot ($name + '.exe')
        $arguments = @('build', '-trimpath')
        $gui = $background -contains $name
        $linkerFlags = @()
        if ($gui) { $linkerFlags += '-H=windowsgui' }
        if ($Version) { $linkerFlags += @('-X', ('github.com/thortain/tendril-public/internal/protocol.BuildVersion=' + $Version)) }
        if ($linkerFlags.Count) { $arguments += @('-ldflags', ($linkerFlags -join ' ')) }
        $arguments += @('-o', $output, ('./cmd/' + $name))
        & $GoExecutable @arguments
        if ($LASTEXITCODE -ne 0) { throw "Windows $name build failed" }
        if ($gui) { Assert-TendrilGuiExecutable $output }
        [pscustomobject]@{
            Command = $name
            Architecture = $Architecture
            Subsystem = $(if ($gui) { 'GUI' } else { 'Console' })
            Version = $(if ($Version) { $Version } else { 'source default' })
            Path = $output
            SHA256 = (Get-FileHash -LiteralPath $output -Algorithm SHA256).Hash.ToLowerInvariant()
        }
    }
}
finally {
    Pop-Location
    foreach ($name in $saved.Keys) {
        [Environment]::SetEnvironmentVariable($name, $saved[$name], 'Process')
    }
}
