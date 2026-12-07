param(
    [Parameter(Mandatory = $true)][string]$GoExecutable,
    [Parameter(Mandatory = $true)][string]$NdkRoot,
    [ValidateSet('arm64', 'amd64')][string]$Architecture = 'arm64',
    [ValidateSet('tendril-endpoint', 'tendril-tray', 'tendril-updater')][string]$Command = 'tendril-endpoint',
    [string]$Version = '',
    [string]$Output = ''
)
$ErrorActionPreference = 'Stop'
if ($Version -and $Version -cnotmatch '\A[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?\z') { throw 'Use a numeric release version with an optional prerelease tag' }
$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$compiler = Join-Path $NdkRoot 'toolchains/llvm/prebuilt/windows-x86_64/bin/clang.exe'
if (-not (Test-Path -LiteralPath $compiler)) { throw 'Android NDK clang was not found' }
if (-not $Output) { $Output = Join-Path $repoRoot "bin/$Command-android-$Architecture" }
$Output = [System.IO.Path]::GetFullPath($Output)
New-Item -ItemType Directory -Force -Path (Split-Path $Output -Parent) | Out-Null
$target = if ($Architecture -eq 'arm64') { 'aarch64-linux-android24' } else { 'x86_64-linux-android24' }
$saved = @{}
foreach ($name in @('GOOS', 'GOARCH', 'CGO_ENABLED', 'CC')) {
    $saved[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}
Push-Location $repoRoot
try {
    $env:GOOS = 'android'
    $env:GOARCH = $Architecture
    $env:CGO_ENABLED = '1'
    $env:CC = '"' + $compiler.Replace('\', '/') + '" --target=' + $target
    $buildArgs = @('build','-trimpath','-buildmode=pie')
    if ($Version) { $buildArgs += @('-ldflags', ('-X github.com/thortain/tendril-public/internal/protocol.BuildVersion=' + $Version)) }
    $buildArgs += @('-o',$Output,"./cmd/$Command")
    & $GoExecutable @buildArgs
    if ($LASTEXITCODE -ne 0) { throw "Android $Architecture build failed" }
    Get-FileHash -LiteralPath $Output -Algorithm SHA256
}
finally {
    Pop-Location
    foreach ($name in $saved.Keys) {
        [Environment]::SetEnvironmentVariable($name, $saved[$name], 'Process')
    }
}
