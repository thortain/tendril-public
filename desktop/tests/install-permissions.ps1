$ErrorActionPreference = 'Stop'
$installer = Join-Path $PSScriptRoot '..\Install-Management.ps1'
$tokens = $null; $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($installer,[ref]$tokens,[ref]$errors)
if ($errors.Count) { throw 'Installer syntax failed.' }
foreach ($name in @('Assert-LocalPath','Protect-Directory')) {
    $function = $ast.FindAll({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst]},$true) | Where-Object Name -eq $name
    if (@($function).Count -ne 1) { throw 'Expected installer boundary helper.' }
    . ([scriptblock]::Create($function.Extent.Text))
}
$scratch = Join-Path ([IO.Path]::GetTempPath()) ('tendril-install-check-' + [guid]::NewGuid().ToString('N'))
$private = Join-Path $scratch 'private'
$foreign = Join-Path $scratch 'foreign'
try {
    New-Item -ItemType Directory -Path $scratch | Out-Null
    Protect-Directory $private
    $before=(Get-Acl -LiteralPath $private).Sddl
    Protect-Directory $private
    if ((Get-Acl -LiteralPath $private).Sddl -cne $before) { throw 'Upgrade changed an already protected ACL.' }
    New-Item -ItemType Directory -Path $foreign | Out-Null
    $before=(Get-Acl -LiteralPath $foreign).Sddl
    $rejected=$false
    try { Protect-Directory $foreign } catch { $rejected=$true }
    if (-not $rejected -or (Get-Acl -LiteralPath $foreign).Sddl -cne $before) { throw 'Unexpected existing permissions were not preserved.' }
    Write-Output 'PASS: first install protects its new folder; upgrade validates existing ACL; unexpected ACL is unchanged and refused.'
} finally {
    # Exact freshly created empty directories only; no recursive deletion.
    foreach ($path in @($private,$foreign,$scratch)) { if (Test-Path -LiteralPath $path) { [IO.Directory]::Delete($path) } }
}
