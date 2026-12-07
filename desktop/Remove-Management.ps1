$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath($PSScriptRoot)
$record = Get-Content -LiteralPath (Join-Path $root 'install.json') -Raw | ConvertFrom-Json
if ($record.Product -cne 'Tendril Management' -or $record.InstallDirectory -ine $root -or
    $record.Version -cnotmatch '^0\.1\.0-preview\.[0-9]+$') { throw 'Unrecognized installation.' }
for ($p=$root; $p; $p=[IO.Path]::GetDirectoryName($p)) {
    if ((Get-Item -LiteralPath $p -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Reparse paths are unsupported.' }
}
$exe = Join-Path $root 'Tendril.Management.exe'
if (Get-Process -Name Tendril.Management -ErrorAction SilentlyContinue | Where-Object {$_.Path -ieq $exe}) { throw 'Close Tendril Management before uninstalling.' }
$package = Get-Content -LiteralPath (Join-Path $root 'package.json') -Raw | ConvertFrom-Json
$files = @($package.Files | ForEach-Object { $_.Path }) + @('package.json','install.json')
$targets = @($files | ForEach-Object {
    $target = [IO.Path]::GetFullPath((Join-Path $root $_))
    if (-not $target.StartsWith(($root + '\'),[StringComparison]::OrdinalIgnoreCase)) { throw 'Uninstall path outside installation.' }
    $target
})
$shell = New-Object -ComObject WScript.Shell
foreach ($folder in @([Environment]::GetFolderPath('DesktopDirectory'),[Environment]::GetFolderPath('Programs'))) {
    $path=Join-Path $folder 'Tendril Management.lnk'
    if ((Test-Path -LiteralPath $path) -and $shell.CreateShortcut($path).TargetPath -ieq $exe) { Remove-Item -LiteralPath $path }
}
$reg = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Tendril.Management'
if ((Get-ItemProperty -Path $reg -ErrorAction SilentlyContinue).InstallLocation -ieq $root) { Remove-Item -LiteralPath $reg }
# Delete listed installed files only. Preserve user settings, broker state and unexpected files.
foreach ($target in $targets) { if (Test-Path -LiteralPath $target -PathType Leaf) { Remove-Item -LiteralPath $target } }
Write-Output 'Tendril Management removed. Connection settings and broker data were preserved.'
