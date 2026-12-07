param(
    [string]$GoExecutable = 'go',
    [string]$DotNetExecutable = 'dotnet',
    [string]$OutputDirectory = '',
    [ValidatePattern('^0\.1\.0-preview\.[0-9]+$')][string]$PackageVersion = '0.1.0-preview.1'
)
$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $root ('dist\management-' + $PackageVersion) }
$output = [IO.Path]::GetFullPath($OutputDirectory)
if (Test-Path -LiteralPath $output) { throw 'Build output must be a new directory.' }
New-Item -ItemType Directory -Path $output | Out-Null
& $DotNetExecutable publish (Join-Path $PSScriptRoot 'windows\Tendril.Management.csproj') -c Release -r win-x64 --self-contained true -o $output --nologo -v minimal
if ($LASTEXITCODE -ne 0) { throw 'Desktop publish failed' }
& (Join-Path $root 'scripts\build-windows.ps1') -GoExecutable $GoExecutable -Command @('tendril-dashboard','tendril-mcp','tendril') -OutputDirectory $output -Version $PackageVersion
if ($LASTEXITCODE -ne 0) { throw 'Companion build failed' }
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'Install-Management.ps1') -Destination $output
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'Remove-Management.ps1') -Destination $output
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'Setup-Management.ps1') -Destination $output
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'Management-Setup.Common.ps1') -Destination $output
$files = @(Get-ChildItem -LiteralPath $output -Recurse -File | ForEach-Object {
    [ordered]@{ Path = [IO.Path]::GetRelativePath($output, $_.FullName); SHA256 = (Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant() }
})
[ordered]@{ Product='Tendril Management'; Version=$PackageVersion; Features=@('native-management-bootstrap-v1'); Files=$files } | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath (Join-Path $output 'package.json') -Encoding utf8
Write-Output ('Desktop package ready: ' + $output)
