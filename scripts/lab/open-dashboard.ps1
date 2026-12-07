param(
    [string]$StateDirectory = (Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril\dashboard')
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$key = $null
$launch = $null
$rng = $null
$mac = $null
try {
    # The key is used only in memory; only a one-use URL goes to the browser.
    # Neither value is printed or written to logs or repository files.
    $key = [IO.File]::ReadAllText((Join-Path $StateDirectory 'launcher-9460.key')).Trim()
    if ($key.Length -lt 32 -or $key.Length -gt 512 -or $key -match '\s') { throw 'Invalid launcher key' }
    # A listener on an idle local port must prove prior possession of the key.
    # Never send the bearer credential to an unverified listener or an old server.
    $nonceBytes = New-Object byte[] 32
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    $rng.GetBytes($nonceBytes)
    $nonce = [Convert]::ToBase64String($nonceBytes).TrimEnd('=').Replace('+','-').Replace('/','_')
    $proof = Invoke-RestMethod -Method Post -Uri 'http://127.0.0.1:9460/api/launch-proof' -Headers @{ 'X-Tendril-Nonce' = $nonce } -TimeoutSec 10 -MaximumRedirection 0
    if ($proof.proof -cnotmatch '^[A-Za-z0-9_-]{43}$') { throw 'Invalid launcher proof' }
    $mac = New-Object Security.Cryptography.HMACSHA256
    $mac.Key = [Text.Encoding]::UTF8.GetBytes($key)
    $expected = $mac.ComputeHash([Text.Encoding]::UTF8.GetBytes('tendril-launch-proof-v1:' + $nonce))
    $actual = [Convert]::FromBase64String($proof.proof.Replace('-','+').Replace('_','/') + '=')
    $difference = 0
    for ($i = 0; $i -lt 32; $i++) { $difference = $difference -bor ($expected[$i] -bxor $actual[$i]) }
    if ($difference -ne 0) { throw 'Dashboard ownership proof failed' }
    $launch = Invoke-RestMethod -Method Post -Uri 'http://127.0.0.1:9460/api/launch' -Headers @{ Authorization = ('Bearer ' + $key) } -TimeoutSec 10 -MaximumRedirection 0
    $destination = [Uri]$launch.url
    if ($destination.Scheme -cne 'http' -or $destination.Host -cne '127.0.0.1' -or $destination.Port -ne 9460 -or $destination.AbsolutePath -cne '/' -or $destination.UserInfo -or -not $destination.Fragment.StartsWith('#connect=')) { throw 'Unexpected dashboard launch destination' }
    if ($destination.Query) {
        if ($destination.Query -cnotmatch '^\?launch=[A-Za-z0-9_-]{43}$') { throw 'Unexpected dashboard launch query' }
        $publicNonce = $destination.Query.Substring(8)
        $publicBytes = [Convert]::FromBase64String($publicNonce.Replace('-','+').Replace('_','/') + '=')
        $canonical = [Convert]::ToBase64String($publicBytes).TrimEnd('=').Replace('+','-').Replace('/','_')
        if ($canonical -cne $publicNonce) { throw 'Invalid dashboard launch query' }
    }
    Start-Process -FilePath $destination.AbsoluteUri | Out-Null
} catch {
    # Do not include the exception or HTTP response, which could contain a URL.
    Write-Error 'Could not open Tendril Dashboard. Check its scheduled task and protected launcher key.' -ErrorAction Continue
    exit 1
} finally {
    if ($rng) { $rng.Dispose() }
    if ($mac) { $mac.Dispose() }
    $key = $null
    $launch = $null
    $destination = $null
}
