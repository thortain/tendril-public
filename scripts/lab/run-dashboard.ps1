param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril'),
    [string]$ClientConfig = ''
)
$ErrorActionPreference = 'Stop'
$runtime = [IO.Path]::GetFullPath($RuntimeRoot)
if (-not $ClientConfig) { $ClientConfig = Join-Path $runtime 'client\client.json' }
$workingDirectory = Join-Path $runtime 'dashboard'
$process = Start-Process -FilePath (Join-Path $runtime 'bin\tendril-dashboard.exe') -ArgumentList @('-config', ('"' + $ClientConfig + '"'), '-listen', '127.0.0.1:9460', '-state-dir', ('"' + $workingDirectory + '"')) -WorkingDirectory $workingDirectory -WindowStyle Hidden -RedirectStandardOutput (Join-Path $workingDirectory 'stdout.log') -RedirectStandardError (Join-Path $workingDirectory 'stderr.log') -PassThru -Wait
exit $process.ExitCode
