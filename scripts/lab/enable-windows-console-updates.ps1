[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$SignedUpdater,
    [Parameter(Mandatory)][ValidatePattern('^[a-fA-F0-9]{64}$')][string]$UpdaterSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-fA-F0-9]{64}$')][string]$PinFileSHA256,
    [string]$PublicKey,
    [string]$EndpointConfig,
    [ValidateSet('TendrilInstallation','TendrilAgentInstallation')][string]$InstallationService = 'TendrilInstallation',
    [string]$InstallDir = (Join-Path $env:ProgramData 'Tendril')
)
$ErrorActionPreference = 'Stop'
function Check([bool]$Condition, [string]$Message) { if (-not $Condition) { throw $Message } }
function JsonBytes($Value) { (New-Object Text.UTF8Encoding($false)).GetBytes(($Value | ConvertTo-Json -Depth 40 -Compress)) }
function Hash([string]$Path) { (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash }
function ReadJson([string]$Path) { [IO.File]::ReadAllText($Path) | ConvertFrom-Json }
function ProtectedPath([string]$Path) {
    $full=[IO.Path]::GetFullPath($Path)
    Check ($full -eq $Path -and $full -match '^[A-Za-z]:\\' -and $full -notmatch '["\r\n]') 'A canonical local installation path is required'
    $item=Get-Item -LiteralPath $full
    Check (-not ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) 'Unexpected reparse point'
    $acl=Get-Acl -LiteralPath $full
    $allowed=@('S-1-5-18','S-1-5-32-544')
    Check ($acl.GetOwner([Security.Principal.SecurityIdentifier]).Value -in $allowed) 'Unexpected installation owner'
    foreach ($rule in $acl.Access) {
        if ($rule.AccessControlType -ne 'Allow' -or ($rule.PropagationFlags -band [Security.AccessControl.PropagationFlags]::InheritOnly)) { continue }
        $sid=$rule.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value
        $write=[Security.AccessControl.FileSystemRights]::Write -bor [Security.AccessControl.FileSystemRights]::Delete -bor [Security.AccessControl.FileSystemRights]::DeleteSubdirectoriesAndFiles -bor [Security.AccessControl.FileSystemRights]::ChangePermissions -bor [Security.AccessControl.FileSystemRights]::TakeOwnership
        Check (-not ($rule.FileSystemRights -band $write) -or $sid -in $allowed) 'Unexpected writer to installation path'
    }
}
function WriteAtomic([string]$Path,[byte[]]$Bytes,[bool]$Replace=$false) {
    $tmp=Join-Path (Split-Path $Path) ('install-'+[guid]::NewGuid().ToString('N')+'.tmp')
    try {
        [IO.File]::WriteAllBytes($tmp,$Bytes)
        if ($Replace) { ProtectedPath $Path; [IO.File]::Replace($tmp,$Path,[NullString]::Value) }
        else { [IO.File]::Move($tmp,$Path) }
    } finally { [IO.File]::Delete($tmp) }
}
function InstallImage([string]$Source,[string]$Target,[string]$Digest) {
    if (Test-Path -LiteralPath $Target) { ProtectedPath $Target }
    else { WriteAtomic $Target ([IO.File]::ReadAllBytes($Source)) }
    Check ((Hash $Target) -eq $Digest) 'Installed bootstrap input differs from the verified release'
}
function AddDirectory([string]$Dir) {
    [void][IO.Directory]::CreateDirectory($Dir)
    ProtectedPath $Dir
}
function CheckConfig([string]$Image,[string]$Config) {
    $process=Start-Process -FilePath $Image -ArgumentList ('-check-config -config "'+$Config+'"') -WindowStyle Hidden -PassThru -Wait
    Check ($process.ExitCode -eq 0) 'Tendril updater preflight failed'
}
function Service([string]$Name) { Get-CimInstance Win32_Service -Filter ("Name='"+$Name+"'") }
function MatchesAction($Svc,[string]$Binary,[string]$Config) {
    $pattern='^(?:"'+[regex]::Escape($Binary)+'"|'+[regex]::Escape($Binary)+')\s+-service\s+-config\s+(?:"'+[regex]::Escape($Config)+'"|'+[regex]::Escape($Config)+')$'
    return ($Svc -and $Svc.StartName -eq 'LocalSystem' -and $Svc.PathName -match $pattern)
}
function ImageAction([string]$Binary,[string]$Config) { '"'+$Binary+'" -service -config "'+$Config+'"' }
function ChangeAction([string]$Action) {
    $ret=Invoke-CimMethod -InputObject (Service 'TendrilEndpoint') -MethodName Change -Arguments @{PathName=$Action}
    Check ($ret.ReturnValue -eq 0) 'Service Control Manager rejected the TendrilEndpoint action'
}
function CheckChild($Presence,[string]$Endpoint,[string]$Commit,[datetime]$Since) {
    if (-not (Test-Path -LiteralPath $Presence)) { return $false }
    try {
        $s=ReadJson $Presence
        $child=Get-CimInstance Win32_Process -Filter ("ProcessId="+[int]$s.pid)
        $parent=Service 'TendrilEndpoint'
        return ($s.state -eq 'Connected' -and ([datetime]$s.updated).ToUniversalTime() -ge $Since -and
          $s.build.commit -eq $Commit -and -not $s.build.modified -and $child.ExecutablePath -eq $Endpoint -and
          $parent.State -eq 'Running' -and $parent.ProcessId -eq $child.ParentProcessId)
    } catch { return $false }
}
Check ([Security.Principal.WindowsIdentity]::GetCurrent().User.Value -eq 'S-1-5-18' -or
    (New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) 'Run as an administrator of the existing service'
ProtectedPath $InstallDir
ProtectedPath (Split-Path $SignedUpdater)
ProtectedPath $SignedUpdater
Check ((Hash $SignedUpdater) -eq $UpdaterSHA256) 'Updater does not match the signed release'
$ep=Join-Path $InstallDir 'tendril-endpoint.exe'
$epConfig=if ($EndpointConfig) { [IO.Path]::GetFullPath($EndpointConfig) } else {Join-Path $InstallDir 'endpoint.json'}
$super=Join-Path $InstallDir 'tendril-updater.exe'
$legacyDir=Join-Path $InstallDir 'updater'
$nested=Join-Path $legacyDir 'config.json'
$root=Join-Path $InstallDir 'installation'
$manager=Join-Path $root 'tendril-installation.exe'
$managerConfig=Join-Path $root 'manager.json'
$existingManager=Service $InstallationService
$alternate=Join-Path $root 'manager.exe'
if (MatchesAction $existingManager $alternate $managerConfig) { $manager=$alternate }
Check (-not $existingManager -or (MatchesAction $existingManager $manager $managerConfig)) 'Conflicting installation manager service'
$managerState=Join-Path $root 'state'
$svc=Service 'TendrilEndpoint'
Check ($svc -and $svc.State -eq 'Running') 'Existing endpoint service is unavailable'
$direct=MatchesAction $svc $ep $epConfig
Check ($direct -or (MatchesAction $svc $super $nested)) 'Unexpected endpoint service action or account'
ProtectedPath $ep
ProtectedPath $epConfig
AddDirectory $root
$lock=[IO.File]::Open((Join-Path $root 'provision.lock'),'OpenOrCreate','Write','None')
try {
    $oldConfig=[IO.File]::ReadAllBytes($epConfig)
    $enrollment=ReadJson $epConfig
    ProtectedPath $enrollment.state_dir
    AddDirectory $managerState
    InstallImage $SignedUpdater $manager $UpdaterSHA256
    if ($direct) {
        Check ($PublicKey -and ((Hash $PublicKey) -eq $PinFileSHA256)) 'A matching independently trusted publisher pin is required'
        ProtectedPath $PublicKey
        AddDirectory $legacyDir
        $pin=Join-Path $legacyDir 'signing.pub'
        InstallImage $PublicKey $pin $PinFileSHA256
        InstallImage $SignedUpdater $super $UpdaterSHA256
        $innerState=Join-Path $legacyDir 'state'
        AddDirectory $innerState
        if (-not (Test-Path -LiteralPath $nested)) {
            WriteAtomic $nested (JsonBytes @{binary=$ep; endpoint_config=$epConfig; state_dir=$innerState; public_key=$pin; manual_only=$true; feed=(Join-Path $legacyDir 'endpoint-feed.json')})
        }
    }
    ProtectedPath $super
    ProtectedPath $legacyDir
    ProtectedPath $nested
    $inner=ReadJson $nested
    $pin=$inner.public_key
    ProtectedPath $pin
    Check ((Hash $pin) -eq $PinFileSHA256 -and $inner.binary -eq $ep -and $inner.endpoint_config -eq $epConfig -and -not $inner.installation) 'Unexpected previous supervisor configuration or trust pin'
    $innerOriginal=[IO.File]::ReadAllBytes($nested)
    $changedInner=$false
    $changedConfig=$false
    $stopped=$false
    $ownsDrain=$false
    $configured=$false
    $request=Join-Path $enrollment.state_dir 'update-request.json'
    $ready=Join-Path $enrollment.state_dir 'update-ready.json'
    $oldAction=$svc.PathName
    $previousPid=$svc.ProcessId
    $nonce=[guid]::NewGuid().ToString('N')
    try {
        if (-not $inner.manual_only) {
            $backup=Join-Path $root 'supervisor.before.json'
            if (-not [IO.File]::Exists($backup)) { WriteAtomic $backup $innerOriginal }
            $inner | Add-Member NoteProperty manual_only $true -Force
            WriteAtomic $nested (JsonBytes $inner) $true
            $changedInner=$true
        }
        if ($direct -and -not $enrollment.presence_file) {
            $backup=Join-Path $root 'endpoint.before.json'
            if (-not [IO.File]::Exists($backup)) { WriteAtomic $backup $oldConfig }
            $enrollment | Add-Member NoteProperty presence_file (Join-Path $root 'presence.json') -Force
            WriteAtomic $epConfig (JsonBytes $enrollment) $true
            $changedConfig=$true
        }
        $outer=@{binary=$ep;endpoint_config=$epConfig;public_key=$pin;state_dir=$managerState;manual_only=$true;supervisor_control=$true;feed='broker://release/installation.json';installation=@{supervisor_binary=$super;supervisor_config=$nested}}
        if ($InstallationService -eq 'TendrilAgentInstallation') { $outer.windows_service_name=$InstallationService }
        if (-not (Test-Path -LiteralPath $managerConfig)) { WriteAtomic $managerConfig (JsonBytes $outer) }
        ProtectedPath $managerConfig
        $expected=ReadJson $managerConfig
        Check ((-not $expected.windows_service_name -and $InstallationService -eq 'TendrilInstallation') -or $expected.windows_service_name -ceq $InstallationService) 'Conflicting installation manager service name'
        Check ($expected.public_key -eq $pin -and $expected.state_dir -eq $managerState -and $expected.feed -ceq $outer.feed -and $expected.manual_only -and $expected.supervisor_control -and $expected.binary -eq $ep -and $expected.endpoint_config -eq $epConfig -and $expected.installation.supervisor_binary -eq $super -and $expected.installation.supervisor_config -eq $nested -and -not $expected.installation.host_binary -and -not $expected.installation.controller_inbox) 'Conflicting installation manager registration'
        if ($direct) {
            CheckConfig $super $nested
            $build=(& $ep -build-info | Out-String | ConvertFrom-Json)
            Check ($build.source_known -and -not $build.modified) 'Unverified existing endpoint build'
            WriteAtomic $request (JsonBytes @{nonce=$nonce;expires=[datetime]::UtcNow.AddSeconds(95).ToString('o')})
            $ownsDrain=$true
            $until=[datetime]::UtcNow.AddSeconds(65)
            $ok=$false
            do {
                if ([IO.File]::Exists($ready)) { try {$a=ReadJson $ready; $ok=($a.nonce -eq $nonce -and $a.pid -eq $previousPid)} catch {} }
                if (-not $ok) {Start-Sleep -Milliseconds 400}
            } while (-not $ok -and [datetime]::UtcNow -lt $until)
            $current=Service 'TendrilEndpoint'
            Check ($ok -and $current.ProcessId -eq $previousPid -and (MatchesAction $current $ep $epConfig)) 'Endpoint did not confirm a safe idle service handoff'
            Stop-Service TendrilEndpoint
            (Get-Service TendrilEndpoint).WaitForStatus('Stopped',[timespan]::FromSeconds(30))
            $stopped=$true
            if ((ReadJson $request).nonce -eq $nonce) { [IO.File]::Delete($request) }
            $ownsDrain=$false
            ChangeAction (ImageAction $super $nested)
            $configured=$true
            $since=[datetime]::UtcNow
            Start-Service TendrilEndpoint
            $until=[datetime]::UtcNow.AddSeconds(75)
            do {
                $ok=CheckChild $enrollment.presence_file $ep $build.commit $since
                if (-not $ok) {Start-Sleep -Milliseconds 500}
            } while (-not $ok -and [datetime]::UtcNow -lt $until)
            Check $ok 'Supervised endpoint did not reconnect with its original build'
        }
        CheckConfig $manager $managerConfig
    } catch {
        if ($ownsDrain -and [IO.File]::Exists($request) -and (ReadJson $request).nonce -eq $nonce) { [IO.File]::Delete($request) }
        if ($stopped) {
            if ((Get-Service TendrilEndpoint).Status -ne 'Stopped') {
                Stop-Service TendrilEndpoint
                (Get-Service TendrilEndpoint).WaitForStatus('Stopped',[timespan]::FromSeconds(30))
            }
            if ($configured) {ChangeAction $oldAction}
        }
        if ($changedConfig) {WriteAtomic $epConfig $oldConfig $true}
        if ($changedInner) {WriteAtomic $nested $innerOriginal $true}
        if ($stopped) {Start-Service TendrilEndpoint}
        throw
    }
    $existing=Service $InstallationService
    if ($existing) { Check (MatchesAction $existing $manager $managerConfig) 'Conflicting installation manager service' }
    else {
        $displayName=if ($InstallationService -eq 'TendrilAgentInstallation') { 'Tendril Agent Installation Manager' } else { 'Tendril installation manager' }
        [void](New-Service -Name $InstallationService -BinaryPathName (ImageAction $manager $managerConfig) -DisplayName $displayName -StartupType Automatic -Description 'Applies signed Tendril updates requested by an authorized operator.')
    }
    foreach ($serviceName in @('TendrilEndpoint',$InstallationService)) {
        & sc.exe failure $serviceName reset= 86400 actions= restart/5000/restart/15000/restart/60000 | Out-Null
        Check ($LASTEXITCODE -eq 0) 'Could not configure native service restart actions'
        & sc.exe failureflag $serviceName 1 | Out-Null
        Check ($LASTEXITCODE -eq 0) 'Could not configure reported-failure recovery'
        $flag=Get-ItemPropertyValue -LiteralPath ('HKLM:\SYSTEM\CurrentControlSet\Services\'+$serviceName) -Name FailureActionsOnNonCrashFailures
        Check ($flag -eq 1) 'Service recovery flag readback mismatch'
    }
    if ((Get-Service $InstallationService).Status -ne 'Running') { Start-Service $InstallationService }
    (Get-Service $InstallationService).WaitForStatus('Running',[timespan]::FromSeconds(30))
    'Independent Windows console update manager running'
} finally { $lock.Dispose() }
