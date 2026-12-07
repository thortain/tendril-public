param(
    [string]$SourceBinary = (Join-Path $PSScriptRoot '..\..\bin\tendril-tray.exe'),
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril'),
    [string]$ClientConfig = '',
    [string]$StatusFile = '',
    [switch]$Start
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'windows-service-common.ps1')
. (Join-Path $PSScriptRoot 'windows-background-common.ps1')
if ((-not $ClientConfig) -eq (-not $StatusFile)) { throw 'Select ClientConfig for a controller or StatusFile for an endpoint' }
$runtime = Get-TendrilLocalPath $RuntimeRoot
$source = (Resolve-Path -LiteralPath $SourceBinary).Path
Assert-TendrilGuiExecutable $source
$binary = Join-Path $runtime 'bin\tendril-tray.exe'
$state = Join-Path $runtime 'dashboard'
foreach ($path in @($runtime, (Split-Path $binary -Parent), $state)) {
    [void](Get-TendrilLocalPath $path)
    New-Item -ItemType Directory -Path $path -Force | Out-Null
}
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
# A user companion has no elevation and must not turn a shared runtime into a
# private runtime by silently removing someone else's grants.
foreach ($path in @($runtime, (Split-Path $binary -Parent), $state)) {
    $acl = Get-Acl -LiteralPath $path
    foreach ($rule in $acl.Access) {
        if ($rule.AccessControlType -eq 'Allow' -and $rule.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value -notin @($sid,'S-1-5-18','S-1-5-32-544')) { throw 'Use a private runtime owned by the selected signed-in account' }
    }
}
if (Get-Process -Name tendril-tray -ErrorAction SilentlyContinue | Where-Object Path -eq $binary) { throw 'Quit the installed tray before updating it; services continue running' }
if ($source -ieq $binary) { throw 'Build to a separate source binary' }
$mode = if ($ClientConfig) { '-config "' + (Get-TendrilLocalPath $ClientConfig) + '"' } else { '-status-file "' + (Get-TendrilLocalPath $StatusFile) + '"' }
$arguments = $mode + ' -state-dir "' + $state + '"'
Copy-Item -LiteralPath $source -Destination $binary -Force
if ((Get-FileHash -LiteralPath $source).Hash -ne (Get-FileHash -LiteralPath $binary).Hash) { throw 'Installed tray digest mismatch' }
$registration = Start-Process -FilePath $binary -ArgumentList ($arguments + ' -autostart on') -WindowStyle Hidden -Wait -PassThru
if ($registration.ExitCode -ne 0) { throw 'Could not register sign-in startup; review the existing Tendril entry' }
$shell = New-Object -ComObject WScript.Shell
$shortcut = $shell.CreateShortcut((Join-Path ([Environment]::GetFolderPath('Programs')) 'Tendril.lnk'))
$shortcut.TargetPath = $binary
$shortcut.Arguments = $arguments
$shortcut.WorkingDirectory = $runtime
$shortcut.Description = 'Tendril tray and local dashboard'
$shortcut.IconLocation = $binary + ',0'
$shortcut.Save()
if ($Start) { Start-Process -FilePath $binary -ArgumentList $arguments -WorkingDirectory $runtime -WindowStyle Hidden | Out-Null }
[pscustomobject]@{ Binary=$binary; Startup='Current user sign-in'; Dashboard='http://127.0.0.1:9460'; Started=[bool]$Start } | ConvertTo-Json
