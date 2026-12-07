# Exact contracts for generated user-session tasks. WQL literals escape both
# backslashes and quotes; exact command lines avoid scanning unrelated hosts.
function Get-TendrilTaskContract {
    param([string]$Runtime, [string]$ConfigPath = '', [ValidateSet('UserEndpoint','ADB','LegacyTray')][string]$Kind = 'UserEndpoint',
          [string]$HealthUrl = 'http://127.0.0.1:9446/health', [string]$PageUrl = 'http://127.0.0.1:9446/',
          [int]$DashboardPort = 0, [string]$TendrilCli = '', [string]$DashboardState = '')
    foreach ($value in @($Runtime,$ConfigPath,$HealthUrl,$PageUrl,$TendrilCli,$DashboardState)) {
        if ($value.Contains('"') -or $value.Contains([char]0) -or $value.Contains("`n") -or $value.Contains("`r")) { throw 'TASK_ACTION: unsupported characters in expected arguments' }
    }
    if (-not [IO.Path]::IsPathRooted($Runtime)) { throw 'TASK_SCOPE: absolute runtime required' }
    $runtimeFull = [IO.Path]::GetFullPath($Runtime).TrimEnd([char[]]'\/')
    if ($runtimeFull.Length -le 2) { throw 'TASK_SCOPE: a drive root is not a runtime' }
    $ps = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
    $binary = Join-Path $runtimeFull 'bin\tendril-endpoint.exe'
    if ($Kind -eq 'LegacyTray') {
        $name = 'Tendril Tray'
        $wrapper = Join-Path $runtimeFull 'tray\tray-windows.ps1'
        $legacyArgs = '-NoLogo -NoProfile -NonInteractive -STA -WindowStyle Hidden -ExecutionPolicy Bypass -File "' + $wrapper + '" -RuntimeRoot "' + $runtimeFull + '" -HealthUrl "' + $HealthUrl + '" -PageUrl "' + $PageUrl + '" -DashboardPort ' + $DashboardPort
        if ($TendrilCli) { $legacyArgs += ' -TendrilCli "' + [IO.Path]::GetFullPath($TendrilCli) + '"' }
        if ($DashboardState) { $legacyArgs += ' -DashboardState "' + [IO.Path]::GetFullPath($DashboardState) + '"' }
        $binary = $ps; $directArgs = $null; $workdir = ''
    } else {
        if ($Kind -eq 'ADB') { $name = 'Tendril ADB Bridge'; $relative = 'adbbridge\config.json'; $wrapper = Join-Path $runtimeFull 'adbbridge\run.ps1' }
        else { $name = 'Tendril User Endpoint'; $relative = 'user\endpoint.json'; $wrapper = Join-Path $runtimeFull 'user\run.ps1' }
        if (-not $ConfigPath) { $ConfigPath = Join-Path $runtimeFull $relative }
        if (-not [IO.Path]::IsPathRooted($ConfigPath)) { throw 'TASK_SCOPE: absolute config required' }
        $ConfigPath = [IO.Path]::GetFullPath($ConfigPath)
        $directArgs = '-config "' + $ConfigPath + '"'
        $workdir = Split-Path -Parent $ConfigPath
        $legacyArgs = '-NoLogo -NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -File "' + $wrapper + '" -RuntimeRoot "' + $runtimeFull + '" -ConfigPath "' + $ConfigPath + '"'
    }
    [pscustomobject]@{ Kind=$Kind; Runtime=$runtimeFull; ConfigPath=$ConfigPath; TaskName=$name; Binary=$binary; DirectArguments=$directArgs; WorkingDirectory=$workdir; LegacyExecutable=$ps; LegacyArguments=$legacyArgs; Wrapper=$wrapper }
}

function Assert-TendrilTaskOwnership {
    param([object]$Task, [string]$Runtime, [string]$AccountSid, [string]$ConfigPath = '',
          [ValidateSet('UserEndpoint','ADB','LegacyTray')][string]$Kind = 'UserEndpoint',
          [object]$Contract = $null, [string]$ExpectedTaskName = '')
    if (-not $Contract) { $Contract = Get-TendrilTaskContract -Runtime $Runtime -ConfigPath $ConfigPath -Kind $Kind }
    if (-not $ExpectedTaskName) { $ExpectedTaskName = $Contract.TaskName }
    if ($Task.TaskPath -ne '\' -or $Task.TaskName -ne $ExpectedTaskName) { throw 'TASK_SCOPE: task name/folder differs from the expected root-folder task' }
    $sid = $Task.Principal.UserId
    if ($sid -notmatch '^S-1-5-') {
        try { $sid = (New-Object Security.Principal.NTAccount($sid)).Translate([Security.Principal.SecurityIdentifier]).Value }
        catch { throw 'TASK_PRINCIPAL: principal could not be resolved' }
    }
    if ($sid -ne $AccountSid -or [string]$Task.Principal.LogonType -ne 'Interactive' -or [string]$Task.Principal.RunLevel -ne 'Limited') { throw 'TASK_PRINCIPAL: account or execution context differs' }
    $actions = @($Task.Actions)
    if ($actions.Count -ne 1) { throw 'TASK_ACTION: exactly one recognized action is required' }
    $a = $actions[0]
    $direct = $Contract.DirectArguments -and $a.Execute -ieq $Contract.Binary -and $a.Arguments -ceq $Contract.DirectArguments -and $a.WorkingDirectory -ieq $Contract.WorkingDirectory
    $legacy = $a.Execute -ieq $Contract.LegacyExecutable -and $a.Arguments -ceq $Contract.LegacyArguments -and [string]::IsNullOrEmpty($a.WorkingDirectory)
    if (-not $direct -and -not $legacy) { throw 'TASK_ACTION: executable, arguments or working directory differs from the generated contract' }
    [pscustomobject]@{ TaskName=$ExpectedTaskName; TaskPath='\'; AccountSid=$AccountSid; Contract=$Contract; Execute=$a.Execute; Arguments=$a.Arguments; WorkingDirectory=$a.WorkingDirectory }
}

function Get-TendrilTaskOwnerProcesses {
    param([object]$Contract)
    function Literal([string]$Value) { "'" + $Value.Replace('\','\\').Replace("'","\'") + "'" }
    $pairs = ,@($Contract.LegacyExecutable, $Contract.LegacyArguments)
    if ($Contract.DirectArguments) { $pairs += ,@($Contract.Binary, $Contract.DirectArguments) }
    $clauses = foreach ($pair in $pairs) {
        $quoted = '"' + $pair[0] + '" ' + $pair[1]
        $commands = 'CommandLine = ' + (Literal $quoted)
        if ($pair[0] -notmatch '\s') { $commands += ' OR CommandLine = ' + (Literal ($pair[0] + ' ' + $pair[1])) }
        '(ExecutablePath = ' + (Literal $pair[0]) + ' AND (' + $commands + '))'
    }
    $rows = @(Get-CimInstance Win32_Process -Filter ($clauses -join ' OR ') -ErrorAction Stop)
    foreach ($row in $rows) {
        if (-not $row.ExecutablePath -or -not $row.CommandLine) { throw 'STOP_UNVERIFIED: process identity inspection was incomplete' }
        foreach ($pair in $pairs) {
            if ($row.ExecutablePath -ine $pair[0]) { continue }
            $quoted = '"' + $pair[0] + '" ' + $pair[1]
            $unquoted = $pair[0] + ' ' + $pair[1]
            if ($row.CommandLine -ceq $quoted -or ($pair[0] -notmatch '\s' -and $row.CommandLine -ceq $unquoted)) { $row; break }
        }
    }
}

function Stop-TendrilTaskAndOwners {
    param([Parameter(Mandatory)][object]$Ownership, [int]$TimeoutSeconds = 20)
    $task = Get-ScheduledTask -TaskName $Ownership.TaskName -TaskPath $Ownership.TaskPath -ErrorAction Stop
    $fresh = Assert-TendrilTaskOwnership -Task $task -AccountSid $Ownership.AccountSid -Contract $Ownership.Contract -ExpectedTaskName $Ownership.TaskName
    if ($fresh.Execute -cne $Ownership.Execute -or $fresh.Arguments -cne $Ownership.Arguments -or $fresh.WorkingDirectory -cne $Ownership.WorkingDirectory) { throw 'TASK_CHANGED: action changed after review' }
    $before = @(Get-TendrilTaskOwnerProcesses -Contract $Ownership.Contract)
    if ([string]$task.State -eq 'Running' -and $before.Count -eq 0) { throw 'STOP_UNVERIFIED: running task has no observable process matching its action' }
    Stop-ScheduledTask -TaskName $Ownership.TaskName -TaskPath $Ownership.TaskPath -ErrorAction Stop
    $deadline = [DateTime]::UtcNow.AddSeconds($TimeoutSeconds)
    do {
        $alive = @(Get-TendrilTaskOwnerProcesses -Contract $Ownership.Contract)
        $current = Get-ScheduledTask -TaskName $Ownership.TaskName -TaskPath $Ownership.TaskPath -ErrorAction Stop
        if ($alive.Count -eq 0 -and [string]$current.State -notin @('Running','Queued')) { return $true }
        Start-Sleep -Milliseconds 250
    } while ([DateTime]::UtcNow -lt $deadline)
    return $false
}
