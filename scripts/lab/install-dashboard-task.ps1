param(
    [string]$SourceBinary = (Join-Path $PSScriptRoot '..\..\bin\tendril-dashboard.exe'),
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril'),
    [string]$ClientConfig = '',
    [string]$Account = ([Security.Principal.WindowsIdentity]::GetCurrent().Name),
    [string]$DesktopPath = ([Environment]::GetFolderPath('DesktopDirectory')),
    [switch]$Start
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
. (Join-Path $PSScriptRoot 'windows-background-common.ps1')

function Get-TendrilTaskLocalPath([string]$Path) {
    if (-not [IO.Path]::IsPathRooted($Path) -or $Path -notmatch '^[A-Za-z]:[\\/]' -or $Path.Contains('"')) { throw 'An absolute local path without quotes is required' }
    # A trailing backslash escapes the closing quote in native Windows argv.
    # Task runtime paths must be below a local drive root, so remove separators.
    $full = [IO.Path]::GetFullPath($Path).TrimEnd([char[]]'\/')
    if ($full.Length -le 2) { throw 'A drive root is not a task runtime directory' }
    $drive = New-Object IO.DriveInfo([IO.Path]::GetPathRoot($full))
    if ($drive.DriveType -notin @([IO.DriveType]::Fixed, [IO.DriveType]::Removable, [IO.DriveType]::Ram)) { throw 'Task paths must be on a local drive; network and device paths are unsupported' }
    return $full
}

$runtime = Get-TendrilTaskLocalPath $RuntimeRoot
if (-not $ClientConfig) { $ClientConfig = Join-Path $runtime 'client\client.json' }
$taskName = 'Tendril Dashboard'
$binary = Join-Path $runtime 'bin\tendril-dashboard.exe'
$config = Get-TendrilTaskLocalPath $ClientConfig
$directory = Join-Path $runtime 'dashboard'
$wrapper = Join-Path $directory 'run.ps1'
$opener = Join-Path $directory 'open-dashboard.ps1'
$launcherKey = Join-Path $directory 'launcher-9460.key'
$shortcutPath = Join-Path (Get-TendrilTaskLocalPath $DesktopPath) 'Tendril Dashboard.lnk'
$powershell = "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe"
$legacyArguments = '-NoLogo -NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -File "' + $wrapper + '" -RuntimeRoot "' + $runtime + '" -ClientConfig "' + $config + '"'
$legacyOpenArguments = '-NoLogo -NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -File "' + $opener + '" -StateDirectory "' + $directory + '"'
$logFile = Join-Path $directory 'stderr.log'
$arguments = '-config "' + $config + '" -listen 127.0.0.1:9460 -state-dir "' + $directory + '" -log-file "' + $logFile + '"'
$openArguments = '-open -state-dir "' + $directory + '"'
$sid = (New-Object Security.Principal.NTAccount($Account)).Translate([Security.Principal.SecurityIdentifier]).Value
$currentSid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
if ($sid -ne $currentSid -and (-not $PSBoundParameters.ContainsKey('RuntimeRoot') -or -not $PSBoundParameters.ContainsKey('DesktopPath'))) { throw 'Installing for another account requires explicit RuntimeRoot and DesktopPath' }
foreach ($value in @($runtime, $config, $directory, $shortcutPath)) { if ($value.Contains('"')) { throw 'Quotes are not supported in installation paths' } }
$trustedSids = @($sid, 'S-1-5-18', 'S-1-5-32-544')

function Assert-PlainPath([string]$Path) {
    $current = [IO.Path]::GetFullPath($Path)
    while ($current) {
        if (Test-Path -LiteralPath $current) {
            if ((Get-Item -LiteralPath $current -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Reparse point is not permitted: $current" }
        }
        $current = [IO.Path]::GetDirectoryName($current)
    }
}

function Assert-PrivateAcl([string]$Path) {
    foreach ($rule in (Get-Acl -LiteralPath $Path).Access) {
        if ($rule.AccessControlType -eq 'Allow' -and $trustedSids -notcontains $rule.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value) {
            throw "Unexpected access grant on $Path; inspect permissions before installation"
        }
    }
}

function Assert-OwnedTask($Task) {
    $action = @($Task.Actions)[0]
    $currentAction = $action.Execute -ieq $binary -and $action.Arguments -ceq $arguments
    $legacyAction = $action.Execute -ieq $powershell -and $action.Arguments -ceq $legacyArguments
    if ($Task.TaskPath -ne '\' -or @($Task.Actions).Count -ne 1 -or (-not $currentAction -and -not $legacyAction) -or $action.WorkingDirectory -ine $directory) {
        throw 'Existing Tendril Dashboard task does not have the expected action; nothing has been stopped'
    }
    $principal = $Task.Principal.UserId
    if ($principal -notmatch '^S-1-') { $principal = (New-Object Security.Principal.NTAccount($principal)).Translate([Security.Principal.SecurityIdentifier]).Value }
    if ($principal -ne $sid -or $Task.Principal.LogonType -ne 'Interactive' -or $Task.Principal.RunLevel -ne 'Limited') {
        throw 'Existing Tendril Dashboard task has an unexpected identity or privilege level'
    }
}

# Parse the actual Windows argv rather than treating a substring in a command
# line as proof that a process belongs to this installation.
if (-not ('TendrilDashboardCommandLine' -as [type])) {
    Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class TendrilDashboardCommandLine {
    [DllImport("shell32.dll", SetLastError = true)]
    private static extern IntPtr CommandLineToArgvW([MarshalAs(UnmanagedType.LPWStr)] string value, out int count);
    [DllImport("kernel32.dll")]
    private static extern IntPtr LocalFree(IntPtr value);
    public static string[] Parse(string value) {
        int count;
        IntPtr block = CommandLineToArgvW(value, out count);
        if (block == IntPtr.Zero) throw new InvalidOperationException("Cannot parse process command line");
        try {
            string[] args = new string[count];
            for (int i = 0; i < count; i++) args[i] = Marshal.PtrToStringUni(Marshal.ReadIntPtr(block, i * IntPtr.Size));
            return args;
        } finally { LocalFree(block); }
    }
}
'@
}

function Get-OwnedProcesses {
    foreach ($candidate in @(Get-CimInstance Win32_Process -Filter "Name='tendril-dashboard.exe'")) {
        if ($candidate.ExecutablePath -ine $binary) { continue }
        if (-not $candidate.CommandLine) { throw 'Cannot verify a dashboard process command line' }
        $argv = [TendrilDashboardCommandLine]::Parse($candidate.CommandLine)
        $owner = Invoke-CimMethod -InputObject $candidate -MethodName GetOwnerSid
        $expectedLog = $argv.Count -eq 7 -or ($argv.Count -eq 9 -and $argv[7] -ceq '-log-file' -and $argv[8] -ieq $logFile)
        if (-not $expectedLog -or $argv[0] -ine $binary -or $argv[1] -cne '-config' -or $argv[2] -ine $config -or $argv[3] -cne '-listen' -or $argv[4] -cne '127.0.0.1:9460' -or $argv[5] -cne '-state-dir' -or $argv[6] -ine $directory -or $owner.ReturnValue -ne 0 -or $owner.Sid -ne $sid) {
            throw 'Installed dashboard binary is running with an unexpected configuration or owner; nothing else will be stopped'
        }
        $candidate
    }
}

foreach ($path in @($runtime, $binary, $config, $directory, $wrapper, $opener, $logFile, $launcherKey, $shortcutPath)) { Assert-PlainPath $path }
foreach ($path in @($runtime, (Join-Path $runtime 'bin'), $config)) {
    if (-not (Test-Path -LiteralPath $path)) { throw "Required existing runtime path is missing: $path" }
    Assert-PrivateAcl $path
}
foreach ($path in @($binary, $directory, $wrapper, $opener, $logFile, $launcherKey)) { if (Test-Path -LiteralPath $path) { Assert-PrivateAcl $path } }
if (-not (Test-Path -LiteralPath (Split-Path -Parent $shortcutPath) -PathType Container)) { throw 'Selected desktop directory is unavailable' }
$shortcutShell = New-Object -ComObject WScript.Shell
$shortcut = $shortcutShell.CreateShortcut($shortcutPath)
if (Test-Path -LiteralPath $shortcutPath) {
    $currentShortcut = $shortcut.TargetPath -ieq $binary -and $shortcut.Arguments -ceq $openArguments
    $legacyShortcut = $shortcut.TargetPath -ieq $powershell -and $shortcut.Arguments -ceq $legacyOpenArguments
    if (-not $currentShortcut -and -not $legacyShortcut) { throw 'Existing desktop shortcut is not the expected Tendril Dashboard launcher' }
}
$SourceBinary = (Resolve-Path -LiteralPath $SourceBinary).Path
if (-not (Test-Path -LiteralPath $SourceBinary -PathType Leaf)) { throw 'Source binary is missing' }
Assert-TendrilGuiExecutable $SourceBinary
if ($SourceBinary -ieq $binary) { throw 'Build to a separate source path before updating the installed binary' }
$existing = Get-ScheduledTask -TaskName $taskName -TaskPath '\' -ErrorAction SilentlyContinue
if ($existing) { Assert-OwnedTask $existing }
$owned = @(Get-OwnedProcesses)
foreach ($listener in @(Get-NetTCPConnection -LocalPort 9460 -State Listen -ErrorAction SilentlyContinue)) {
    if ($owned.ProcessId -notcontains $listener.OwningProcess -or $listener.LocalAddress -ne '127.0.0.1') { throw 'Port 9460 is already occupied outside the expected dashboard loopback process' }
}

New-Item -ItemType Directory -Path $directory -Force | Out-Null
Assert-PrivateAcl $directory
$stage = Join-Path $directory ('dashboard-' + [Guid]::NewGuid().ToString('N') + '.next.exe')
Copy-Item -LiteralPath $SourceBinary -Destination $stage
$expectedHash = (Get-FileHash -LiteralPath $SourceBinary -Algorithm SHA256).Hash
if ((Get-FileHash -LiteralPath $stage -Algorithm SHA256).Hash -ne $expectedHash) { throw 'Staged binary hash mismatch' }
$restart = $Start -or ($existing -and $existing.State -eq 'Running')
$backup = $null
if (Test-Path -LiteralPath $binary -PathType Leaf) {
    $history = Join-Path $directory 'history'
    Assert-PlainPath $history
    New-Item -ItemType Directory -Path $history -Force | Out-Null
    Assert-PrivateAcl $history
    $backup = Join-Path $history ('tendril-dashboard-' + [DateTime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '.exe')
    Copy-Item -LiteralPath $binary -Destination $backup
}

# Only the verified dashboard task and its exact account-owned child are stopped.
# Stop-ScheduledTask can return before the child exits, so check the child too.
if ($existing) { Stop-ScheduledTask -TaskName $taskName -TaskPath '\' }
foreach ($candidate in @(Get-OwnedProcesses)) {
    $process = Get-Process -Id $candidate.ProcessId -ErrorAction SilentlyContinue
    if ($process) {
        if ($process.Path -ine $binary) { throw 'Dashboard process identity changed during update' }
        try { $process.Kill(); if (-not $process.WaitForExit(10000)) { throw 'Dashboard process did not exit in time' } } catch { if (-not $process.HasExited) { throw } }
    }
}
Copy-Item -LiteralPath $stage -Destination $binary -Force
if ((Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash -ne $expectedHash) { throw 'Installed binary hash mismatch; retained backup is available in dashboard\history' }
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'run-dashboard.ps1') -Destination $wrapper -Force
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'open-dashboard.ps1') -Destination $opener -Force
# This exact generated staging file is no longer needed; no recursive cleanup.
Remove-Item -LiteralPath $stage

$action = New-ScheduledTaskAction -Execute $binary -Argument $arguments -WorkingDirectory $directory
$principal = New-ScheduledTaskPrincipal -UserId $sid -LogonType Interactive -RunLevel Limited
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $sid
$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 3 -RestartInterval ([TimeSpan]::FromMinutes(1)) -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName $taskName -TaskPath '\' -Description 'Tendril dashboard on loopback only in the selected interactive session' -Action $action -Principal $principal -Trigger $trigger -Settings $settings -Force | Out-Null
$shortcut.TargetPath = $binary
$shortcut.Arguments = $openArguments
$shortcut.WorkingDirectory = $directory
$shortcut.WindowStyle = 1
$shortcut.Description = 'Open the local Tendril operator dashboard'
$shortcut.IconLocation = $binary + ',0'
$shortcut.Save()
if ($restart) { Start-ScheduledTask -TaskName $taskName -TaskPath '\' }
$task = Get-ScheduledTask -TaskName $taskName -TaskPath '\'
Assert-OwnedTask $task
[pscustomobject]@{ Name=$task.TaskName; State=$task.State.ToString(); Principal=$task.Principal.UserId; LogonType=$task.Principal.LogonType.ToString(); RunLevel=$task.Principal.RunLevel.ToString(); Listen='127.0.0.1:9460'; SHA256=$expectedHash; PreviousBinary=$backup; StartRequested=[bool]$restart } | ConvertTo-Json
