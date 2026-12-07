param([string]$GoExe = 'go')
$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'This drill requires native Windows Task Scheduler' }
. (Join-Path $PSScriptRoot 'windows-task-ownership.ps1')
$runtime = Join-Path ([IO.Path]::GetTempPath()) ("tendril task's drill-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $runtime, (Join-Path $runtime 'bin'), (Join-Path $runtime 'user') | Out-Null
$source = Join-Path $runtime 'fixture.go'
# A GUI-subsystem fixture exercises the real scheduler without enrolling an
# endpoint, starting a console window or touching an installed task.
[IO.File]::WriteAllText($source, @'
package main
import ("encoding/json"; "flag"; "os"; "strconv"; "time")
func main() {
 p := flag.String("config", "", ""); flag.Parse()
 b, err := os.ReadFile(*p); if err != nil { os.Exit(2) }
 var c struct { Marker string }; if json.Unmarshal(b, &c) != nil { os.Exit(3) }
 if os.WriteFile(c.Marker, []byte(strconv.Itoa(os.Getpid())), 0600) != nil { os.Exit(4) }
 for { time.Sleep(time.Second) }
}
'@, [Text.UTF8Encoding]::new($false))
$binary = Join-Path $runtime 'bin\tendril-endpoint.exe'
& $GoExe build -ldflags '-H=windowsgui' -o $binary $source
if ($LASTEXITCODE -ne 0) { throw 'fixture build failed' }
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$names = @(); $processes = @()
$baseName = 'Tendril Verification ' + [guid]::NewGuid().ToString('N')
$principal = New-ScheduledTaskPrincipal -UserId $sid -LogonType Interactive -RunLevel Limited
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew
try {
  foreach ($role in @('target','sentinel')) {
    $config = Join-Path $runtime ('user\' + $role + '.json')
    $marker = Join-Path $runtime ($role + '.pid')
    [IO.File]::WriteAllText($config, (@{marker=$marker} | ConvertTo-Json), [Text.UTF8Encoding]::new($false))
    $action = New-ScheduledTaskAction -Execute $binary -Argument ('-config "' + $config + '"') -WorkingDirectory (Split-Path -Parent $config)
    $name = $baseName + ' ' + $role
    Register-ScheduledTask -TaskName $name -TaskPath '\' -Action $action -Principal $principal -Settings $settings | Out-Null
    $names += $name
    Start-ScheduledTask -TaskName $name -TaskPath '\'
    $deadline = [DateTime]::UtcNow.AddSeconds(15)
    while (-not (Test-Path -LiteralPath $marker) -and [DateTime]::UtcNow -lt $deadline) { Start-Sleep -Milliseconds 100 }
    if (-not (Test-Path -LiteralPath $marker)) { throw 'fixture did not start through Task Scheduler' }
    $process = Get-Process -Id ([int][IO.File]::ReadAllText($marker)) -ErrorAction Stop
    if ($process.Path -ine $binary) { throw 'fixture PID does not own the expected executable' }
    $processes += $process
  }
  $contract = Get-TendrilTaskContract -Runtime $runtime -ConfigPath (Join-Path $runtime 'user\target.json')
  $target = Get-ScheduledTask -TaskName ($baseName + ' target') -TaskPath '\'
  $ownership = Assert-TendrilTaskOwnership -Task $target -AccountSid $sid -Contract $contract -ExpectedTaskName $target.TaskName
  $observed = @(Get-TendrilTaskOwnerProcesses -Contract $contract)
  if ($observed.Count -ne 1 -or $observed[0].ProcessId -ne $processes[0].Id) { throw 'exact process selection did not distinguish the target from the same-binary sentinel' }

  $sentinel = Get-ScheduledTask -TaskName ($baseName + ' sentinel') -TaskPath '\'
  $denied = $false
  try { Assert-TendrilTaskOwnership -Task $sentinel -AccountSid $sid -Contract $contract -ExpectedTaskName $sentinel.TaskName | Out-Null } catch { $denied = $true }
  if (-not $denied -or $processes[1].HasExited) { throw 'foreign-config task was accepted or stopped' }

  if (-not (Stop-TendrilTaskAndOwners -Ownership $ownership)) { throw 'owned task stop was not confirmed' }
  if (-not $processes[0].WaitForExit(5000)) { throw 'task process remained alive after confirmed stop' }
  Unregister-ScheduledTask -TaskName $ownership.TaskName -TaskPath '\' -Confirm:$false
  if (Get-ScheduledTask -TaskName $ownership.TaskName -TaskPath '\' -ErrorAction SilentlyContinue) { throw 'task remained registered' }
  if ($processes[1].HasExited -or (Get-ScheduledTask -TaskName $sentinel.TaskName -TaskPath '\').State -ne 'Running') { throw 'same-binary unrelated task did not survive' }
  Write-Output 'TASK-OWNERSHIP-DRILL: direct GUI task started, exact process observed, stopped and unregistered; unrelated same-binary task refused and left running.'
  Write-Output 'Legacy wrapper argument checks are covered separately; installed tasks and sign-in behavior were not exercised.'
} finally {
  foreach ($name in $names) {
    $task = Get-ScheduledTask -TaskName $name -TaskPath '\' -ErrorAction SilentlyContinue
    if ($task) {
      if (@($task.Actions).Count -ne 1 -or $task.Actions[0].Execute -ine $binary) { Write-Warning 'A disposable task changed owner; leaving it for inspection'; continue }
      Stop-ScheduledTask -TaskName $name -TaskPath '\' -ErrorAction SilentlyContinue
      Unregister-ScheduledTask -TaskName $name -TaskPath '\' -Confirm:$false -ErrorAction SilentlyContinue
    }
  }
  foreach ($process in $processes) {
    if (-not $process.HasExited) { $process.Kill(); $process.WaitForExit(5000) | Out-Null }
    $process.Dispose()
  }
  # Retain the exclusively created fixture files for inspection.
}
