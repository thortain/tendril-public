param(
    [string]$RuntimeRoot = (Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril'),
    [string]$HealthUrl = 'http://127.0.0.1:9446/health',
    [string]$PageUrl = 'http://127.0.0.1:9446/',
    [string]$TendrilCli = '',
    [string]$DashboardState = '',
    [int]$DashboardPort = 0,
    [int]$IntervalSeconds = 20
)
$ErrorActionPreference = 'Stop'
# Per-user Tendril tray for a signed-in Windows desktop. Status comes only
# from the machine's own surfaces: the endpoint health page when present,
# otherwise the dashboard port (controller desktops). Keys, tokens and
# operator credentials are never touched here.
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
[Windows.Forms.Application]::EnableVisualStyles()
if (-not $TendrilCli) { $TendrilCli = Join-Path $RuntimeRoot 'bin\tendril.exe' }
if (-not $DashboardState) { $DashboardState = Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Tendril\dashboard' }

function Get-TendrilStatus {
    try {
        $response = Invoke-WebRequest -UseBasicParsing -Uri $HealthUrl -TimeoutSec 3
        $health = $response.Content | ConvertFrom-Json
        if ($health.connected) { return ('Tendril: connected (' + $health.name + ')') }
        if ($health.last_registered) { return 'Tendril: endpoint was registered, now unreachable to the broker' }
        return 'Tendril: endpoint started but never registered'
    } catch {
        if ($DashboardPort -le 0) { return 'Tendril: no local agent health on this machine (start the endpoint with -health, or set -DashboardPort)' }
        $listener = $null
        try {
            $listener = [System.Net.Sockets.TcpClient]::new('127.0.0.1', $DashboardPort)
            return ('Tendril: dashboard reachable on 127.0.0.1:' + $DashboardPort)
        } catch {
            return ('Tendril: no local agent health and no dashboard on port ' + $DashboardPort)
        } finally {
            if ($listener) { $listener.Close() }
        }
    }
}

$icon = New-Object Windows.Forms.NotifyIcon
$icon.Icon = [System.Drawing.SystemIcons]::Application
$icon.Visible = $true
$icon.Text = 'Tendril'

$menu = New-Object Windows.Forms.ContextMenuStrip
$statusItem = $menu.Items.Add('Status')
$statusItem.Enabled = $false
$refreshItem = $menu.Items.Add('Refresh')
$refreshItem.Add_Click({
    $text = Get-TendrilStatus
    $statusItem.Text = $text
    $icon.Text = $text
})
$openItem = $menu.Items.Add('Open dashboard')
$openItem.Add_Click({
    # Prefer the shared CLI primitive: it redeems the launcher key for a
    # one-use ticket and hands the browser the authenticated link.
    if ($DashboardPort -gt 0 -and (Test-Path -LiteralPath $TendrilCli) -and (Test-Path -LiteralPath $DashboardState)) {
        & $TendrilCli dashboard-launch -state $DashboardState -port $DashboardPort | Out-Null
    } else {
        Start-Process $PageUrl
    }
})
$separator = $menu.Items.Add('-')
$separator.Enabled = $false
$quitItem = $menu.Items.Add('Quit tray')
$quitItem.Add_Click({ [Windows.Forms.Application]::Exit() })
$icon.ContextMenuStrip = $menu

$timer = New-Object Windows.Forms.Timer
$timer.Interval = [Math]::Max(5000, $IntervalSeconds * 1000)
$timer.Add_Tick({
    $text = Get-TendrilStatus
    $statusItem.Text = $text
    $icon.Text = $text
})
$timer.Start()
$statusItem.Text = Get-TendrilStatus
$icon.Text = $statusItem.Text
[Windows.Forms.Application]::Run()
$timer.Dispose()
$icon.Dispose()
Write-Output 'tray closed; agent and service execution are unaffected'
