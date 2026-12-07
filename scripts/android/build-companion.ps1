param(
    [Parameter(Mandatory = $true)][string]$SdkRoot,
    [string]$JdkRoot = $env:JAVA_HOME,
    [string]$BuildToolsVersion = '36.1.0',
    [int]$CompileSdk = 36,
    [string]$OutputDirectory = '',
    [string]$KeyStorePath = '',
    [string]$KeyStorePasswordFile = '',
    [string]$KeyAlias = 'tendril'
)
$ErrorActionPreference = 'Stop'
$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
if (-not $JdkRoot) { $JdkRoot = Split-Path (Split-Path (Get-Command javac).Source -Parent) -Parent }
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $repoRoot 'dist/android-companion' }
$outputRoot = [IO.Path]::GetFullPath($OutputDirectory)
$buildRoot = Join-Path $outputRoot ('build-' + [guid]::NewGuid().ToString('N'))
$toolsRoot = Join-Path $SdkRoot ('build-tools/' + $BuildToolsVersion)
$androidJar = Join-Path $SdkRoot ('platforms/android-' + $CompileSdk + '/android.jar')
$sourceRoot = Join-Path $repoRoot 'android/companion'
foreach ($required in @($androidJar, "$toolsRoot/aapt2.exe", "$toolsRoot/lib/d8.jar", "$JdkRoot/bin/javac.exe")) {
    if (-not (Test-Path -LiteralPath $required)) { throw "Required build tool is missing: $required" }
}
if ($KeyStorePath -and (-not $KeyStorePasswordFile)) { throw 'Signing requires an external password file; do not pass secrets as arguments.' }
New-Item -ItemType Directory -Force -Path $outputRoot, $buildRoot, "$buildRoot/res/drawable", "$buildRoot/classes", "$buildRoot/generated", "$buildRoot/dex" | Out-Null
function Invoke-BuildTool([string]$Executable, [string[]]$Arguments) {
    & $Executable @Arguments
    if ($LASTEXITCODE -ne 0) { throw "Android build step failed: $([IO.Path]::GetFileName($Executable))" }
}
Copy-Item -LiteralPath (Join-Path $repoRoot 'assets/brand/tendril-256.png') -Destination "$buildRoot/res/drawable/tendril_logo.png"
[xml]$mark = Get-Content -Raw -LiteralPath (Join-Path $repoRoot 'assets/brand/tendril-small.svg')
$paths = @($mark.svg.path | ForEach-Object { '<path android:fillColor="#FFFFFFFF" android:pathData="' + $_.d + '"/>' }) -join ''
$vector = '<vector xmlns:android="http://schemas.android.com/apk/res/android" android:width="24dp" android:height="24dp" android:viewportWidth="96" android:viewportHeight="96">' + $paths + '</vector>'
[IO.File]::WriteAllText("$buildRoot/res/drawable/ic_notification.xml", $vector, [Text.UTF8Encoding]::new($false))
Invoke-BuildTool "$toolsRoot/aapt2.exe" @('compile', '--dir', "$buildRoot/res", '-o', "$buildRoot/resources.zip")
Invoke-BuildTool "$toolsRoot/aapt2.exe" @('link', '--manifest', "$sourceRoot/AndroidManifest.xml", '-I', $androidJar, '--java', "$buildRoot/generated", '-o', "$buildRoot/base.apk", "$buildRoot/resources.zip")
$sources = @(Get-ChildItem -LiteralPath "$sourceRoot/src", "$buildRoot/generated" -Filter '*.java' -Recurse | ForEach-Object { '"' + $_.FullName.Replace('\', '/') + '"' })
[IO.File]::WriteAllLines("$buildRoot/sources.txt", $sources, [Text.UTF8Encoding]::new($false))
Invoke-BuildTool "$JdkRoot/bin/javac.exe" @('--release', '8', '-encoding', 'UTF-8', '-cp', $androidJar, '-d', "$buildRoot/classes", "@$buildRoot/sources.txt")
Invoke-BuildTool "$JdkRoot/bin/jar.exe" @('cf', "$buildRoot/classes.jar", '-C', "$buildRoot/classes", '.')
Invoke-BuildTool "$JdkRoot/bin/java.exe" @('-cp', "$toolsRoot/lib/d8.jar", 'com.android.tools.r8.D8', '--lib', $androidJar, '--min-api', '26', '--output', "$buildRoot/dex", "$buildRoot/classes.jar")
Add-Type -AssemblyName System.IO.Compression.FileSystem
$zip = [IO.Compression.ZipFile]::Open("$buildRoot/base.apk", [IO.Compression.ZipArchiveMode]::Update)
try { [IO.Compression.ZipFileExtensions]::CreateEntryFromFile($zip, "$buildRoot/dex/classes.dex", 'classes.dex', [IO.Compression.CompressionLevel]::Optimal) | Out-Null } finally { $zip.Dispose() }
$unsigned = Join-Path $outputRoot 'tendril-companion-unsigned.apk'
Invoke-BuildTool "$toolsRoot/zipalign.exe" @('-f', '-p', '4', "$buildRoot/base.apk", $unsigned)
if ($KeyStorePath) {
    $signed = Join-Path $outputRoot 'tendril-companion.apk'
    Invoke-BuildTool "$JdkRoot/bin/java.exe" @('-jar', "$toolsRoot/lib/apksigner.jar", 'sign', '--ks', $KeyStorePath, '--ks-key-alias', $KeyAlias, '--ks-pass', ('file:' + $KeyStorePasswordFile), '--out', $signed, $unsigned)
    Invoke-BuildTool "$JdkRoot/bin/java.exe" @('-jar', "$toolsRoot/lib/apksigner.jar", 'verify', '--verbose', $signed)
    Get-FileHash -LiteralPath $signed -Algorithm SHA256
} else { Get-FileHash -LiteralPath $unsigned -Algorithm SHA256 }
