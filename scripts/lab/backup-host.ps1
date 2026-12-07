param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Tendril'),
    [string]$ConfigPath = '',
    [string]$SnapshotRoot = '',
    [int]$Keep = 7
)
$ErrorActionPreference = 'Stop'
# Snapshot a running Tendril host and prune to the newest $Keep snapshots.
# The broker stays online; each snapshot inherits the protected runtime ACL.
if (-not $ConfigPath) { $ConfigPath = Join-Path $RuntimeRoot 'host\host.json' }
if (-not $SnapshotRoot) { $SnapshotRoot = Join-Path $RuntimeRoot 'host\snapshots' }
foreach ($value in @($RuntimeRoot,$ConfigPath,$SnapshotRoot)) {
    if (-not [IO.Path]::IsPathRooted($value) -or $value.Contains('"')) { throw 'Absolute local paths without quotes are required' }
}
if ($Keep -lt 1) { throw 'Keep must be at least 1' }
$exe = Join-Path $RuntimeRoot 'bin\tendril-host.exe'
if (-not (Test-Path -LiteralPath $exe -PathType Leaf)) { throw "broker binary missing: $exe" }
if (-not (Test-Path -LiteralPath $ConfigPath -PathType Leaf)) { throw "host configuration missing: $ConfigPath" }
New-Item -ItemType Directory -Path $SnapshotRoot -Force | Out-Null
$stamp = (Get-Date).ToUniversalTime().ToString('yyyyMMddTHHmmssZ')
$out = Join-Path $SnapshotRoot ("tendril-$stamp.tar.gz")
& $exe -config $ConfigPath backup -out $out
if ($LASTEXITCODE -ne 0) { throw "backup failed with exit $LASTEXITCODE" }
Get-ChildItem -LiteralPath $SnapshotRoot -Filter 'tendril-*.tar.gz' | Sort-Object LastWriteTime -Descending | Select-Object -Skip $Keep | Remove-Item -Force
Write-Output "snapshot: $out (keeping $Keep newest)"
