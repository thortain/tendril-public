# Shared local installation checks. No remote credentials or host inventory.
function Assert-TendrilAdministrator {
    $principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
    if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'Run this service operation from an elevated PowerShell session' }
}

function Get-TendrilLocalPath([string]$Path) {
    if (-not [IO.Path]::IsPathRooted($Path) -or $Path -notmatch '^[A-Za-z]:[\\/]' -or $Path.Contains('"')) { throw 'An absolute local path without quotes is required' }
    $full = [IO.Path]::GetFullPath($Path).TrimEnd('\')
    if ($full.Length -le 3) { throw 'A drive root is not a Tendril runtime directory' }
    $current = $full
    while ($current) {
        if ((Test-Path -LiteralPath $current) -and ((Get-Item -LiteralPath $current -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Reparse point is not permitted: $current" }
        $current = [IO.Path]::GetDirectoryName($current)
    }
    return $full
}

function Assert-TendrilChild([string]$Root, [string]$Path) {
    if (-not $Path.StartsWith($Root.TrimEnd('\') + '\', [StringComparison]::OrdinalIgnoreCase)) { throw 'Selected path must be inside the runtime directory' }
}

function Set-TendrilDirectoryAcl([string]$Path, [string]$ServiceRights = '') {
    $acl = New-Object Security.AccessControl.DirectorySecurity
    $acl.SetAccessRuleProtection($true, $false)
    foreach ($sid in 'S-1-5-18', 'S-1-5-32-544') {
        $identity = New-Object Security.Principal.SecurityIdentifier($sid)
        $acl.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule($identity, 'FullControl', 'ContainerInherit,ObjectInherit', 'None', 'Allow')))
    }
    if ($ServiceRights) {
        $identity = New-Object Security.Principal.SecurityIdentifier('S-1-5-19')
        $acl.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule($identity, $ServiceRights, 'ContainerInherit,ObjectInherit', 'None', 'Allow')))
    }
    Set-Acl -LiteralPath $Path -AclObject $acl
}

function Get-TendrilPrivateRange([string]$CIDR) {
    $parts = $CIDR.Split('/')
    if ($parts.Count -ne 2 -or $parts[1] -notmatch '^\d{1,2}$') { throw 'An explicit private IPv4 CIDR is required' }
    $address = [Net.IPAddress]::Parse($parts[0])
    $prefix = [int]$parts[1]
    if ($address.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or $prefix -gt 32) { throw 'An IPv4 prefix from 0 to 32 is required' }
    $bytes = $address.GetAddressBytes()
    $value = [uint64]$bytes[0]*16777216 + [uint64]$bytes[1]*65536 + [uint64]$bytes[2]*256 + $bytes[3]
    $size = [uint64][Math]::Pow(2, 32-$prefix)
    $first = [uint64]([Math]::Floor($value / $size) * $size)
    $last = $first + $size - 1
    if (-not (($first -ge 167772160 -and $last -le 184549375) -or ($first -ge 2886729728 -and $last -le 2887778303) -or ($first -ge 3232235520 -and $last -le 3232301055))) { throw 'The entire subnet must be contained within RFC1918 private space' }
    if ($value -ne $first) { throw 'Use the canonical network address for the subnet' }
}

# Self-reported nonzero exits must use the configured recovery actions too.
# Preserve the operator's existing action delays. Read back the persisted SCM
# flag; Windows may defer applying a changed flag until its next startup.
function Enable-TendrilReportedFailureRecovery([string]$Name) {
    if ($Name -notmatch '^Tendril(?:Host|Endpoint|Installation)(?:Test-[a-f0-9]+)?$') { throw 'Recovery policy is scoped to Tendril or an owned test service' }
    & sc.exe failureflag $Name 1 | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not enable reported-failure recovery' }
    $flag = Get-ItemPropertyValue -LiteralPath ('HKLM:\SYSTEM\CurrentControlSet\Services\' + $Name) -Name FailureActionsOnNonCrashFailures
    if ($flag -ne 1) { throw 'Reported-failure recovery readback mismatch' }
}

function Update-TendrilServiceBinary([string]$Name, [string]$Binary, [string]$Source, [string]$Config, [string]$History, [string]$Envelope = '', [string]$PubKey = '', [string]$VerifyConfig = '', [string]$VerifyDevice = '') {
    # Optional reconnect verification: $VerifyDevice is a device NAME checked
    # through the controller client API ($VerifyConfig). Independent recovery:
    # if the new binary starts as a service but never re-registers, the
    # previous binary is restored and its re-registration is verified too.
    function Test-TendrilDeviceOnline {
        $cli = Join-Path (Split-Path -Parent $Binary) 'tendril.exe'
        if (-not (Test-Path -LiteralPath $cli -PathType Leaf)) { throw 'Stage tendril.exe next to the service binary to verify re-registration' }
        $deadline = (Get-Date).AddSeconds(40)
        while ((Get-Date) -lt $deadline) {
            $devices = & $cli devices -config $VerifyConfig 2>$null | ConvertFrom-Json
            if ($devices | Where-Object { $_.name -eq $VerifyDevice -and $_.online }) { return $true }
            Start-Sleep -Seconds 2
        }
        return $false
    }
    if ([bool]$Envelope -ne [bool]$PubKey) { throw 'The signed gate requires both Envelope and PubKey' }
    if ([bool]$VerifyConfig -ne [bool]$VerifyDevice) { throw 'Re-registration verification requires both VerifyConfig and VerifyDevice' }
    if ($Envelope) {
        # Trust starts in the protected installed runtime. Never execute a
        # verifier supplied by the candidate directory or downloaded bundle.
        $cli = Get-TendrilLocalPath (Join-Path (Split-Path -Parent $Binary) 'tendril.exe')
        if (-not (Test-Path -LiteralPath $cli -PathType Leaf)) { throw 'Install a trusted tendril.exe beside the current service binary before using the signed gate' }
        & $cli update verify-binary -envelope (Get-TendrilLocalPath $Envelope) -pubkey (Get-TendrilLocalPath $PubKey) -out $Source
        if ($LASTEXITCODE -ne 0) { throw 'UPDATE_GATE_REJECTED: the signed manifest does not admit this candidate; the service was not touched' }
    }
    $sourceHash = (Get-FileHash -LiteralPath $Source -Algorithm SHA256).Hash
    if ([IO.Path]::GetFullPath($Source) -ieq $Binary) { throw 'The replacement must be a separate source file' }
    $service = Get-CimInstance Win32_Service -Filter ("Name='" + $Name + "'")
    $expected = '^"?' + [regex]::Escape($Binary) + '"?\s+-service\s+-config\s+"?' + [regex]::Escape($Config) + '"?$'
    if (-not $service -or $service.PathName -notmatch $expected -or $service.State -ne 'Running') { throw 'Expected running Tendril service/configuration was not found' }
    if ($Name -eq 'TendrilHost') { Enable-TendrilReportedFailureRecovery -Name $Name }
    New-Item -ItemType Directory -Path $History -Force | Out-Null
    $backup = Join-Path $History ($Name + '-' + [DateTime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '.exe')
    Copy-Item -LiteralPath $Binary -Destination $backup
    Stop-Service -Name $Name
    (Get-Service $Name).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
    try {
        Copy-Item -LiteralPath $Source -Destination $Binary -Force
        if ((Get-FileHash -LiteralPath $Binary -Algorithm SHA256).Hash -ne $sourceHash) { throw 'Replacement hash mismatch' }
        Start-Service -Name $Name
        (Get-Service $Name).WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
        if ($VerifyConfig -and $VerifyDevice -and -not (Test-TendrilDeviceOnline)) {
            throw 'UPDATE_ROLLED_BACK: the new binary runs as a service but never re-registered with the broker'
        }
    } catch {
        $failure = $_
        Stop-Service -Name $Name -ErrorAction SilentlyContinue
        (Get-Service $Name).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
        Copy-Item -LiteralPath $backup -Destination $Binary -Force
        Start-Service -Name $Name
        if ($VerifyConfig -and $VerifyDevice -and -not (Test-TendrilDeviceOnline)) {
            Write-Warning 'UPDATE_ROLLED_BACK_AND_UNVERIFIED: previous binary started but did not re-register with the broker; needs attention'
        }
        throw $failure
    }
    [pscustomobject]@{ Service=$Name; State=(Get-Service $Name).Status.ToString(); BinarySHA256=$sourceHash.ToLowerInvariant(); PreviousBinary=$backup } | ConvertTo-Json
}
