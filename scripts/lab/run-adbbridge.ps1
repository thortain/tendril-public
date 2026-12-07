param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril'),
    [string]$ConfigPath = ''
)
$ErrorActionPreference = 'Stop'
$runtime = [IO.Path]::GetFullPath($RuntimeRoot)
if (-not $ConfigPath) { $ConfigPath = Join-Path $runtime 'adbbridge\config.json' }
$process = Start-Process -FilePath (Join-Path $runtime 'bin\tendril-endpoint.exe') -ArgumentList @('-config', ('"' + $ConfigPath + '"')) -WorkingDirectory (Split-Path -Parent $ConfigPath) -WindowStyle Hidden -PassThru -Wait
exit $process.ExitCode
