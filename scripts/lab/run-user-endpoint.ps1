param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril'),
    [string]$ConfigPath = ''
)
$ErrorActionPreference = 'Stop'
# Runs the signed-in-session companion endpoint inside the selected user's
# own interactive session; its identity is that account, never the service's.
$runtime = [IO.Path]::GetFullPath($RuntimeRoot)
if (-not $ConfigPath) { $ConfigPath = Join-Path $runtime 'user\endpoint.json' }
$process = Start-Process -FilePath (Join-Path $runtime 'bin\tendril-endpoint.exe') -ArgumentList @('-config', ('"' + $ConfigPath + '"')) -WorkingDirectory (Split-Path -Parent $ConfigPath) -WindowStyle Hidden -PassThru -Wait
exit $process.ExitCode
