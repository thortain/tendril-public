param(
    [Parameter(Mandatory)][string]$ClientConfig,
    [string]$PackageDirectory = $PSScriptRoot,
    [string]$InstallRoot = (Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Programs\Tendril Management'),
    [string]$SettingsDirectory = (Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Tendril\Management'),
    [ValidateRange(1024,65535)][int]$Port = 9462,
    [switch]$NoShortcuts,
    [switch]$NoRegistration
)
$ErrorActionPreference = 'Stop'
function Assert-LocalPath([string]$Path) {
    if ($Path -notmatch '^[A-Za-z]:\\' -or $Path.Substring(2).Contains(':') -or $Path.Contains('"')) { throw 'A local absolute path is required.' }
    for ($p = [IO.Path]::GetFullPath($Path); $p; $p = [IO.Path]::GetDirectoryName($p)) {
        if ((Test-Path -LiteralPath $p) -and ((Get-Item -LiteralPath $p -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Reparse paths are unsupported.' }
    }
}
function Protect-Directory([string]$Path) {
    Assert-LocalPath $Path
    $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User
    if (Test-Path -LiteralPath $Path) {
        $current = Get-Acl -LiteralPath $Path
        $allowed = @($sid.Value, 'S-1-5-18', 'S-1-5-32-544')
        $rules = @($current.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier]))
        $unexpected = @($rules | Where-Object {
            $_.IdentityReference.Value -notin $allowed -or $_.AccessControlType -ne 'Allow' -or
            $_.FileSystemRights -ne [Security.AccessControl.FileSystemRights]::FullControl -or
            $_.InheritanceFlags -ne [Security.AccessControl.InheritanceFlags]'ContainerInherit,ObjectInherit'
        })
        if (-not $current.AreAccessRulesProtected -or $rules.Count -ne 3 -or $unexpected.Count -ne 0 -or
            $current.GetOwner([Security.Principal.SecurityIdentifier]).Value -ne $sid.Value) {
            throw 'Existing application folder has unexpected permissions; no ACL changes were attempted.'
        }
        return
    }
    New-Item -ItemType Directory -Path $Path -Force | Out-Null
    $acl = New-Object Security.AccessControl.DirectorySecurity
    $acl.SetAccessRuleProtection($true, $false)
    $acl.SetOwner($sid)
    foreach ($identity in @($sid, [Security.Principal.SecurityIdentifier]'S-1-5-18', [Security.Principal.SecurityIdentifier]'S-1-5-32-544')) {
        $rule = New-Object Security.AccessControl.FileSystemAccessRule($identity,'FullControl','ContainerInherit,ObjectInherit','None','Allow')
        $acl.AddAccessRule($rule)
    }
    Set-Acl -LiteralPath $Path -AclObject $acl
}
foreach ($p in @($ClientConfig,$PackageDirectory,$InstallRoot,$SettingsDirectory)) { Assert-LocalPath $p }
if (-not (Test-Path -LiteralPath $ClientConfig -PathType Leaf)) { throw 'Client configuration is missing.' }
$package = Get-Content -LiteralPath (Join-Path $PackageDirectory 'package.json') -Raw | ConvertFrom-Json
if ($package.Product -cne 'Tendril Management' -or $package.Version -cnotmatch '^0\.1\.0-preview\.[0-9]+$') { throw 'Unexpected package.' }
$install = [IO.Path]::GetFullPath((Join-Path $InstallRoot $package.Version))
$repeatInstall = Test-Path -LiteralPath $install
if ($repeatInstall) {
    $record = Get-Content -LiteralPath (Join-Path $install 'install.json') -Raw | ConvertFrom-Json
    if ($record.Product -cne $package.Product -or $record.Version -cne $package.Version -or $record.InstallDirectory -ine $install) { throw 'Existing installation identity mismatch.' }
}
$verified = @()
foreach ($file in $package.Files) {
    $source = [IO.Path]::GetFullPath((Join-Path $PackageDirectory $file.Path))
    $target = [IO.Path]::GetFullPath((Join-Path $install $file.Path))
    if (-not $source.StartsWith(([IO.Path]::GetFullPath($PackageDirectory).TrimEnd('\') + '\'),[StringComparison]::OrdinalIgnoreCase) -or
        -not $target.StartsWith(($install + '\'),[StringComparison]::OrdinalIgnoreCase)) { throw 'Package path escapes its directory.' }
    Assert-LocalPath $source
    if ((Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash -ine $file.SHA256) { throw 'Package hash mismatch.' }
    $verified += [pscustomobject]@{Source=$source;Target=$target;Hash=$file.SHA256}
}
Protect-Directory $InstallRoot
Protect-Directory $SettingsDirectory
Protect-Directory $install
foreach ($file in $verified) {
    if (-not $repeatInstall) {
        New-Item -ItemType Directory -Path ([IO.Path]::GetDirectoryName($file.Target)) -Force | Out-Null
        Copy-Item -LiteralPath $file.Source -Destination $file.Target
    }
    Assert-LocalPath $file.Target
    if ((Get-FileHash -LiteralPath $file.Target -Algorithm SHA256).Hash -ine $file.Hash) { throw 'Installed file verification failed.' }
}
Copy-Item -LiteralPath (Join-Path $PackageDirectory 'package.json') -Destination (Join-Path $install 'package.json')
$settings = Join-Path $SettingsDirectory 'settings.json'
$theme = 'dark'
$existingSettings = $null
if (Test-Path -LiteralPath $settings) {
    $existingSettings = Get-Content -LiteralPath $settings -Raw | ConvertFrom-Json
    if ($existingSettings.Theme -in @('dark','light')) { $theme = $existingSettings.Theme }
}
$configPath = [IO.Path]::GetFullPath($ClientConfig)
if (!$existingSettings -or $existingSettings.ClientConfig -ine $configPath -or
    $existingSettings.Port -ne $Port -or $existingSettings.Theme -cne $theme) {
    @{ClientConfig=$configPath;Port=$Port;Theme=$theme} | ConvertTo-Json | Set-Content -LiteralPath $settings -Encoding utf8
}
$shortcuts = @()
if (-not $NoShortcuts) {
$shell = New-Object -ComObject WScript.Shell
foreach ($folder in @([Environment]::GetFolderPath('DesktopDirectory'), [Environment]::GetFolderPath('Programs'))) {
    $path = Join-Path $folder 'Tendril Management.lnk'
    if (Test-Path -LiteralPath $path) {
        $previous = $shell.CreateShortcut($path)
        if (-not $previous.TargetPath.StartsWith(($InstallRoot.TrimEnd('\') + '\'),[StringComparison]::OrdinalIgnoreCase)) { throw 'A different application owns the shortcut.' }
    }
    $shortcut = $shell.CreateShortcut($path)
    $shortcut.TargetPath = Join-Path $install 'Tendril.Management.exe'
    $shortcut.Arguments = '--settings "' + $settings + '"'
    $shortcut.WorkingDirectory = $install
    $shortcut.IconLocation = $shortcut.TargetPath + ',0'
    $shortcut.Description = 'Manage Tendril devices, commands, files and retained jobs.'
    $shortcut.Save()
    $shortcuts += $path
}
}
@{Product='Tendril Management';Version=$package.Version;InstallDirectory=$install;Shortcuts=$shortcuts} | ConvertTo-Json -Depth 3 | Set-Content -LiteralPath (Join-Path $install 'install.json') -Encoding utf8
$reg = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Tendril.Management'
if (-not $NoRegistration) {
New-Item -Path $reg -Force | Out-Null
$uninstall = 'powershell.exe -NoProfile -File "' + (Join-Path $install 'Remove-Management.ps1') + '"'
foreach ($entry in @{DisplayName='Tendril Management (Preview)';DisplayVersion=$package.Version;Publisher='Tendril';InstallLocation=$install;DisplayIcon=(Join-Path $install 'Tendril.Management.exe');UninstallString=$uninstall}.GetEnumerator()) {
    New-ItemProperty -Path $reg -Name $entry.Key -Value $entry.Value -PropertyType String -Force | Out-Null
}
New-ItemProperty -Path $reg -Name NoModify -Value 1 -PropertyType DWord -Force | Out-Null
New-ItemProperty -Path $reg -Name NoRepair -Value 1 -PropertyType DWord -Force | Out-Null
}
[pscustomobject]@{Installed=$true;Version=$package.Version;Executable=(Join-Path $install 'Tendril.Management.exe');Shortcuts=$shortcuts;RebootRequired=$false}
