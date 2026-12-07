#requires -Version 5.1
# Signed-release chain drill (portable PowerShell counterpart of
# update-release-chain-drill.sh): build a versioned candidate, sign a manifest,
# serve the artifact over loopback HTTP, walk every UPDATE-01 rejection, then a
# clean fetch + verify-binary + guarded update swap. Scratch-only: touches no
# service, no pilot state; safe to re-run. On Windows hosts it exercises
# exactly the shapes the scoped update helpers rely on; the artifact server is
# a PowerShell HttpListener (no python dependency on pilot hosts).
param(
    [string]$RepoRoot = (Join-Path $PSScriptRoot '..\..'),
    [string]$Scratch = '',
    [string]$GoExe = 'go'
)
$ErrorActionPreference = 'Stop'
$RepoRoot = [IO.Path]::GetFullPath($RepoRoot)
# Exclusively-owned child scratch: the drill creates its OWN directory below
# any caller-supplied base and removes only that - never whatever already
# lived at -Scratch. Existence means someone else owns it: refuse.
$baseParent = if ($Scratch) { [IO.Path]::GetFullPath($Scratch) } else { [IO.Path]::GetTempPath() }
$Scratch = Join-Path $baseParent ('lab-run-' + [Guid]::NewGuid().ToString('N').Substring(0, 12))
if (Test-Path -LiteralPath $Scratch) { throw "lab scratch already exists (exclusive ownership required): $Scratch" }
New-Item -ItemType Directory -Path $Scratch | Out-Null
$serve = Join-Path $Scratch 'serve'
$bin = Join-Path $Scratch 'bin'
New-Item -ItemType Directory -Path $serve, $bin -Force | Out-Null
$exe = if ($env:OS -eq 'Windows_NT') { '.exe' } else { '' }
$goos = (& $GoExe env GOOS).Trim()
$goarch = (& $GoExe env GOARCH).Trim()
if ($LASTEXITCODE -ne 0 -or -not $goos) { throw 'go toolchain not usable' }
function Step([string]$m) { Write-Output "== $m ==" }
function MustContain([string]$label, [string]$text, [string]$needle) {
    if ($text -notlike ('*' + $needle + '*')) { throw ('DRILL-FAIL [' + $label + ']: expected *' + $needle + '*, got: ' + $text) }
    Write-Output ('ok [' + $label + ']: ' + $needle)
}
$job = $null
Push-Location $RepoRoot
try {
    & $GoExe build -o (Join-Path 'bin' ('tendril' + $exe)) ./cmd/tendril
    if ($LASTEXITCODE -ne 0) { throw 'CLI build failed' }
    $cli = Join-Path $RepoRoot ('bin' + [IO.Path]::DirectorySeparatorChar + 'tendril' + $exe)
    & $GoExe build -o (Join-Path $bin ('agent' + $exe)) ./cmd/tendril-endpoint
    if ($LASTEXITCODE -ne 0) { throw 'prior endpoint build failed' }
    $artifactName = "tendril-endpoint-$goos-$goarch"
    & $GoExe build -trimpath -ldflags '-X github.com/thortain/tendril-public/internal/protocol.BuildVersion=0.2.0' -o (Join-Path $serve $artifactName) ./cmd/tendril-endpoint
    if ($LASTEXITCODE -ne 0) { throw 'candidate build failed' }

    & $cli update keygen -key (Join-Path $Scratch 'sign.key') -out (Join-Path $Scratch 'pub.key') | Out-Null
    & $cli update keygen -key (Join-Path $Scratch 'other.key') -out (Join-Path $Scratch 'other.pub') | Out-Null
    $sha = (Get-FileHash -LiteralPath (Join-Path $serve $artifactName) -Algorithm SHA256).Hash.ToLowerInvariant()
    $size = (Get-Item -LiteralPath (Join-Path $serve $artifactName)).Length
    # Hand-built manifest JSON: identical bytes across PowerShell versions
    # (ConvertTo-Json array quirks vary between 5.1 and 7+).
    function New-ManifestJson([string]$version, [string]$built, [string]$expires) {
        ('{"version":"' + $version + '","built":"' + $built + '","expires":"' + $expires +
         '","artifacts":[{"os":"' + $goos + '","arch":"' + $goarch + '","file":"' + $artifactName +
         '","sha256":"' + $sha + '","size":' + $size + '}]}')
    }
    $now = [DateTime]::UtcNow
    $built = $now.AddMinutes(-1).ToString('yyyy-MM-ddTHH:mm:ssZ')
    $expires = $now.AddDays(30).ToString('yyyy-MM-ddTHH:mm:ssZ')
    $manifestJson = New-ManifestJson '0.2.0' $built $expires
    [IO.File]::WriteAllText((Join-Path $Scratch 'manifest.json'), $manifestJson, [Text.UTF8Encoding]::new($false))
    & $cli update sign -file (Join-Path $Scratch 'manifest.json') -key (Join-Path $Scratch 'sign.key') -out (Join-Path $Scratch 'env.json') | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'signing failed' }
    $envJsonRaw = [IO.File]::ReadAllText((Join-Path $Scratch 'env.json'))

    # loopback artifact server in a background PowerShell job
    $port = 0
    $probe = New-Object Net.Sockets.TcpListener([Net.IPAddress]::Loopback, 0)
    $probe.Start(); $port = $probe.LocalEndpoint.Port; $probe.Stop()
    $job = Start-Job -ScriptBlock {
        param($dir, $port)
        $l = New-Object Net.HttpListener
        $l.Prefixes.Add("http://127.0.0.1:$port/")
        $l.Start()
        $served = 0
        while ($served -lt 10) {
            $ctx = $l.GetContext()
            $rel = $ctx.Request.Url.AbsolutePath.TrimStart('/')
            if ($rel -eq 'ping') {
                $ctx.Response.StatusCode = 200
            } else {
                $path = Join-Path $dir $rel
                if (Test-Path -LiteralPath $path) {
                    $bytes = [IO.File]::ReadAllBytes($path)
                    $ctx.Response.ContentType = 'application/octet-stream'
                    $ctx.Response.ContentLength64 = $bytes.Length
                    $ctx.Response.OutputStream.Write($bytes, 0, $bytes.Length)
                    $served++
                } else { $ctx.Response.StatusCode = 404 }
            }
            $ctx.Response.Close()
        }
        $l.Stop()
    } -ArgumentList $serve, $port
    $ready = $false
    foreach ($try in 1..20) {
        try { Invoke-WebRequest -UseBasicParsing -Uri ("http://127.0.0.1:$port/ping") -TimeoutSec 2 | Out-Null; $ready = $true; break }
        catch { Start-Sleep -Milliseconds 400 }
    }
    if (-not $ready) {
        Receive-Job $job
        throw ('artifact server never became ready on port ' + $port + '; on Windows a non-admin HttpListener needs the URL reserved first: netsh http add urlacl url=http://127.0.0.1:' + $port + '/ user=Everyone (remove after), or run the drill from an elevated PowerShell')
    }
    $baseUrl = "http://127.0.0.1:$port"

    Step 'verify (good manifest, trusted key)'
    $out = & $cli update verify -envelope (Join-Path $Scratch 'env.json') -pubkey (Join-Path $Scratch 'pub.key') | Out-String
    if ($LASTEXITCODE -ne 0) { throw 'DRILL-FAIL: good-verify command failed' }
    MustContain 'good-verify' $out '0.2.0'

    Step 'untrusted publisher key rejects'
    $out = & $cli update verify -envelope (Join-Path $Scratch 'env.json') -pubkey (Join-Path $Scratch 'other.pub') 2>&1 | Out-String
    if ($LASTEXITCODE -eq 0) { throw 'DRILL-FAIL: untrusted gate accepted the invalid candidate' }
    MustContain 'untrusted' $out 'UPDATE_UNTRUSTED'

    Step 'tampered manifest (version changed inside the signed envelope) rejects'
    [IO.File]::WriteAllText((Join-Path $Scratch 'env-tampered.json'), ($envJsonRaw -replace '\x220\.2\.0\x22','"0.3.0"'), [Text.UTF8Encoding]::new($false))
    $out = & $cli update verify -envelope (Join-Path $Scratch 'env-tampered.json') -pubkey (Join-Path $Scratch 'pub.key') 2>&1 | Out-String
    if ($LASTEXITCODE -eq 0) { throw 'DRILL-FAIL: tampered gate accepted the invalid candidate' }
    MustContain 'tampered' $out 'UPDATE_UNTRUSTED'

    Step 'expired manifest rejects at verify (real clock)'
    [IO.File]::WriteAllText((Join-Path $Scratch 'manifest-exp.json'), (New-ManifestJson '0.2.0' ($now.AddDays(-2).ToString('yyyy-MM-ddTHH:mm:ssZ')) ($now.AddDays(-1).ToString('yyyy-MM-ddTHH:mm:ssZ'))), [Text.UTF8Encoding]::new($false))
    & $cli update sign -file (Join-Path $Scratch 'manifest-exp.json') -key (Join-Path $Scratch 'sign.key') -out (Join-Path $Scratch 'env-exp.json') | Out-Null
    $out = & $cli update verify -envelope (Join-Path $Scratch 'env-exp.json') -pubkey (Join-Path $Scratch 'pub.key') 2>&1 | Out-String
    if ($LASTEXITCODE -eq 0) { throw 'DRILL-FAIL: expired gate accepted the invalid candidate' }
    MustContain 'expired' $out 'UPDATE_EXPIRED'

    Step 'disallowed downgrade rejects'
    [IO.File]::WriteAllText((Join-Path $Scratch 'manifest-old.json'), (New-ManifestJson '0.0.5' $built $expires), [Text.UTF8Encoding]::new($false))
    & $cli update sign -file (Join-Path $Scratch 'manifest-old.json') -key (Join-Path $Scratch 'sign.key') -out (Join-Path $Scratch 'env-old.json') | Out-Null
    $out = & $cli update verify -envelope (Join-Path $Scratch 'env-old.json') -pubkey (Join-Path $Scratch 'pub.key') 2>&1 | Out-String
    if ($LASTEXITCODE -eq 0) { throw 'DRILL-FAIL: downgrade gate accepted the invalid candidate' }
    MustContain 'downgrade' $out 'UPDATE_DOWNGRADE'

    Step 'fetch + verify-binary (hash gate)'
    $staged = Join-Path $bin ('staged' + $exe)
    $out = & $cli update fetch -envelope (Join-Path $Scratch 'env.json') -pubkey (Join-Path $Scratch 'pub.key') -base-url $baseUrl -out $staged 2>&1 | Out-String
    if ($LASTEXITCODE -ne 0) { throw "fetch failed: $out" }
    $out = & $cli update verify-binary -envelope (Join-Path $Scratch 'env.json') -pubkey (Join-Path $Scratch 'pub.key') -out $staged | Out-String
    if ($LASTEXITCODE -ne 0) { throw 'DRILL-FAIL: verify-binary command failed' }
    MustContain 'verify-binary' $out $sha.Substring(0, 12)

    Step 'tampered staged bytes reject at verify-binary'
    $fs = [IO.File]::Open($staged, [IO.FileMode]::Open, [IO.FileAccess]::Write, [IO.FileShare]::None)
    $fs.Seek(0, [IO.SeekOrigin]::End) | Out-Null
    $fs.WriteByte(120)   # one byte appended: hash must no longer match
    $fs.Close()
    $out = & $cli update verify-binary -envelope (Join-Path $Scratch 'env.json') -pubkey (Join-Path $Scratch 'pub.key') -out $staged 2>&1 | Out-String
    if ($LASTEXITCODE -eq 0) { throw 'DRILL-FAIL: staged-tamper gate accepted the invalid candidate' }
    MustContain 'staged-tamper' $out 'UPDATE_CANDIDATE_MISMATCH'

    Step 're-fetch clean, then guarded swap with expectation'
    $out = & $cli update fetch -envelope (Join-Path $Scratch 'env.json') -pubkey (Join-Path $Scratch 'pub.key') -base-url $baseUrl -out $staged 2>&1 | Out-String
    if ($LASTEXITCODE -ne 0) { throw "re-fetch failed: $out" }
    $agent = Join-Path $bin ('agent' + $exe)
    $out = & $cli update swap -binary $agent -staged $staged -expect-version '0.2.0' | Out-String
    if ($LASTEXITCODE -ne 0) { throw 'DRILL-FAIL: swap-applied command failed' }
    MustContain 'swap-applied' $out 'applied_version'
    MustContain 'swap-0.2.0' $out '0.2.0'
    MustContain 'backup-kept' $out 'tendril-backup'
    $live = & $agent -version | Out-String
    if ($LASTEXITCODE -ne 0) { throw 'DRILL-FAIL: live-version-0.2.0 command failed' }
    MustContain 'live-version-0.2.0' $live '0.2.0'

    Step 'wrong expect-version refuses, leaving the installed binary alone'
    $staged2 = Join-Path $bin ('staged2' + $exe)
    & $cli update fetch -envelope (Join-Path $Scratch 'env.json') -pubkey (Join-Path $Scratch 'pub.key') -base-url $baseUrl -out $staged2 2>&1 | Out-Null
    $out = & $cli update swap -binary $agent -staged $staged2 -expect-version '9.9.9' 2>&1 | Out-String
    if ($LASTEXITCODE -eq 0) { throw 'DRILL-FAIL: expect-refusal gate accepted the invalid candidate' }
    MustContain 'expect-refusal' $out 'refusing to install'
    $live = & $agent -version | Out-String
    if ($LASTEXITCODE -ne 0) { throw 'DRILL-FAIL: still-0.2.0 command failed' }
    MustContain 'still-0.2.0' $live '0.2.0'

    Write-Output 'RELEASE-CHAIN-DRILL: all gates behaved as specified'
} finally {
    if ($job) {
        Stop-Job $job -ErrorAction SilentlyContinue
        Remove-Job $job -Force -ErrorAction SilentlyContinue
    }
    Pop-Location
    $resolved = [IO.Path]::GetFullPath($Scratch)
    $parent = [IO.Path]::GetFullPath($baseParent).TrimEnd([char[]]'\/')
    if ([IO.Path]::GetDirectoryName($resolved) -ne $parent -or (Split-Path -Leaf $resolved) -notlike 'lab-run-*') { throw 'Refusing scratch cleanup outside the owned child directory' }
    $item = Get-Item -LiteralPath $resolved -ErrorAction SilentlyContinue
    if ($item -and ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Refusing cleanup through a replaced scratch link' }
    Remove-Item -LiteralPath $resolved -Recurse -Force -ErrorAction SilentlyContinue
}
