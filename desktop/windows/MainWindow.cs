using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Text.Json;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

namespace Tendril.Management;

internal sealed partial class MainWindow : Form
{
    private readonly string settingsPath;
    private readonly string profile;
    private Settings settings;
    private readonly WebView2 web = new() { Dock = DockStyle.Fill, DefaultBackgroundColor = Color.FromArgb(246, 248, 245) };
    private readonly ToolStripStatusLabel status = new("Starting local workspace…");
    private readonly CancellationTokenSource lifetime = new();
    private readonly Panel notice = new() { Dock = DockStyle.Fill, BackColor = Color.FromArgb(246, 248, 245) };
    private readonly Label noticeText = new() { Dock = DockStyle.Fill, Padding = new Padding(48), AutoSize = false,
        ForeColor = Color.FromArgb(23, 62, 50), Font = new Font("Segoe UI", 15), Text = "Opening Tendril Management…" };
    private DashboardSession? dashboard;
    private RegisteredWaitHandle? activation;
    private bool busy;
    private readonly System.Windows.Forms.Timer health = new() { Interval = 3000 };
    private readonly ToolStripMenuItem darkMode = new("Dark mode") { CheckOnClick = true };
    private string? appliedTheme;

    public MainWindow(string path, EventWaitHandle activate)
    {
        settingsPath = path;
        profile = Path.GetDirectoryName(path)!;
        Settings.SecureDirectory(profile);
        settings = Settings.Load(path);
        Text = "Tendril Management · Preview";
        Icon = Icon.ExtractAssociatedIcon(Application.ExecutablePath);
        MinimumSize = new Size(840, 620); Size = new Size(1320, 880); StartPosition = FormStartPosition.CenterScreen;
        Font = new Font("Segoe UI", 10);
        var menu = new MenuStrip { BackColor = Color.White, Padding = new Padding(8, 5, 8, 5) };
        var workspace = new ToolStripMenuItem("Workspace");
        workspace.DropDownItems.Add("Reconnect", null, async (_, _) => await Connect());
        workspace.DropDownItems.Add("Lock workspace", null, (_, _) => CoverWorkspace());
        workspace.DropDownItems.Add("Choose client configuration…", null, async (_, _) => await ChooseConfig());
        workspace.DropDownItems.Add("Open web interface", null, async (_, _) => await OpenWeb());
        workspace.DropDownItems.Add(new ToolStripSeparator());
        workspace.DropDownItems.Add("Exit", null, (_, _) => Close());
        menu.Items.Add(workspace);
        menu.Items.Add("Reload view", null, (_, _) => { if (!busy && CanAccess() && web.CoreWebView2 != null) web.Reload(); });
        darkMode.Checked = settings.Theme == "dark";
        darkMode.Click += async (_, _) => {
            string theme = darkMode.Checked ? "dark" : "light";
            ApplyTheme(theme);
            settings = settings with { Theme = theme }; settings.Save(settingsPath);
            if (web.CoreWebView2 != null && Policy.IsLocalPage(web.Source?.AbsoluteUri ?? "", settings.Port))
                await web.ExecuteScriptAsync("setTendrilTheme(" + JsonSerializer.Serialize(theme) + ")");
        };
        menu.Items.Add(darkMode);
        menu.Items.Add("About", null, (_, _) => MessageBox.Show(this,
            "Tendril Management · Desktop preview\n\nThe same devices, commands, files and retained jobs as the web interface.\n\nUses your existing operator permissions. No AI account or management harness is required. Closing this window does not cancel accepted remote jobs.",
            "About Tendril Management", MessageBoxButtons.OK, MessageBoxIcon.Information));
        var strip = new StatusStrip { BackColor = Color.White }; strip.Items.Add(status);
        retry.Click += async (_, _) => { if (covered) await VerifyOperator(); else await Connect(); };
        notice.Controls.Add(noticeText); notice.Controls.Add(retry);
        Controls.Add(web); Controls.Add(notice); Controls.Add(strip); Controls.Add(menu); MainMenuStrip = menu;
        ApplyTheme(settings.Theme);
        notice.BringToFront();
        Shown += async (_, _) =>
        {
            health.Start();
            activation = ThreadPool.RegisterWaitForSingleObject(activate, (_, _) => {
                if (!IsDisposed && IsHandleCreated) BeginInvoke(() => { WindowState = FormWindowState.Normal; Show(); Activate(); });
            }, null, Timeout.Infinite, false);
            await Connect();
        };
        health.Tick += async (_, _) => await ObserveConnection();
    }

    private async Task InitializeWeb()
    {
        if (web.CoreWebView2 != null) return;
        Settings.SecureDirectory(profile);
        // Never accept environment-injected remote-debugging or arbitrary profile overrides.
        foreach (string name in Environment.GetEnvironmentVariables().Keys)
            if (name.StartsWith("WEBVIEW2_", StringComparison.OrdinalIgnoreCase)) Environment.SetEnvironmentVariable(name, null);
        var environment = await CoreWebView2Environment.CreateAsync(null, Path.Combine(profile, "WebView"));
        await web.EnsureCoreWebView2Async(environment);
        var core = web.CoreWebView2 ?? throw new InvalidOperationException();
        core.Settings.AreHostObjectsAllowed = false; core.Settings.IsWebMessageEnabled = false;
        core.Settings.AreDevToolsEnabled = false; core.Settings.AreDefaultContextMenusEnabled = false;
        core.Settings.IsPasswordAutosaveEnabled = false; core.Settings.IsGeneralAutofillEnabled = false;
        await core.AddScriptToExecuteOnDocumentCreatedAsync(
            $"if (window === window.top && location.origin === 'http://127.0.0.1:{settings.Port}' && location.pathname === '/') Object.defineProperty(window,'tendrilDesktop',{{value:true}});");
        core.NavigationStarting += (_, e) => { e.Cancel = covered || dashboard?.Running != true || !Policy.IsWorkspace(e.Uri, settings.Port); };
        core.FrameNavigationStarting += (_, e) => { e.Cancel = true; };
        core.NewWindowRequested += (_, e) => { e.Handled = true; };
        core.PermissionRequested += (_, e) => { e.State = CoreWebView2PermissionState.Deny; };
        core.AddWebResourceRequestedFilter("*", CoreWebView2WebResourceContext.All);
        core.WebResourceRequested += (_, e) => {
            if (covered || dashboard?.Running != true || !Policy.IsResource(e.Request.Uri, settings.Port))
                e.Response = environment.CreateWebResourceResponse(Stream.Null, 403, "External navigation blocked", "Content-Type: text/plain");
        };
        core.DownloadStarting += (_, e) =>
        {
            if (!Policy.IsResource(e.DownloadOperation.Uri, settings.Port)) { e.Cancel = true; return; }
            using var save = new SaveFileDialog { FileName = Path.GetFileName(e.ResultFilePath), OverwritePrompt = true };
            if (save.ShowDialog(this) != DialogResult.OK) { e.Cancel = true; return; }
            e.ResultFilePath = save.FileName; e.Handled = true;
        };
        core.NavigationCompleted += async (_, e) => {
            if (covered) return;
            if (!e.IsSuccess) { trustedDocument = false; ShowError("The workspace could not load."); return; }
            trustedDocument = dashboard?.Running == true && Policy.IsWorkspace(web.Source?.AbsoluteUri ?? "", settings.Port);
            await ObserveConnection();
        };
        core.ProcessFailed += (_, _) => ShowError("The embedded browser stopped. Close and reopen Tendril Management; accepted remote work is unaffected.");
    }

    private async Task Connect()
    {
        if (busy || lifetime.IsCancellationRequested || !CanAccess()) return;
        int generation = sessionGeneration;
        busy = true; status.Text = "Connecting…";
        try
        {
            if (settings.ClientConfig.Length == 0)
            {
                using var pick = new OpenFileDialog { Title = "Select your Tendril client configuration", Filter = "Tendril client configuration (*.json)|*.json", CheckFileExists = true };
                if (pick.ShowDialog(this) != DialogResult.OK) { ShowError("Choose an existing client configuration from Workspace to connect."); return; }
                settings = settings with { ClientConfig = pick.FileName }; settings.Save(settingsPath);
            }
            await InitializeWeb();
            if (generation != sessionGeneration || !CanAccess()) return;
            if (dashboard != null && !dashboard.Running) { dashboard.Dispose(); dashboard = null; }
            dashboard ??= new DashboardSession(settings, Path.Combine(profile, "Dashboard"), lifetime.Token);
            string link = await dashboard.Connect();
            if (generation != sessionGeneration || lifetime.IsCancellationRequested || !CanAccess()) return;
            if (trustedDocument && Policy.IsWorkspace(web.Source?.AbsoluteUri ?? "", settings.Port)) {
                string code = new Uri(link).Fragment["#connect=".Length..];
                await web.ExecuteScriptAsync("resumeTendrilDesktop(" + JsonSerializer.Serialize(code) + ")");
            } else {
                web.CoreWebView2.Navigate(link);
            }
            nextRecovery = DateTimeOffset.UtcNow.AddSeconds(8);
        }
        catch (OperationCanceledException) { }
        catch
        {
            if (generation != sessionGeneration || covered) return;
            dashboard?.Dispose(); dashboard = null;
            nextRecovery = DateTimeOffset.UtcNow.AddSeconds(30);
            ShowError("The local companion could not restore the workspace. Check the selected configuration and port.");
        }
        finally { busy = false; }
    }

    private async Task ObserveConnection()
    {
        if (IsDisposed || lifetime.IsCancellationRequested || !CanAccess() || busy || observing) return;
        if (trustedDocument && dashboard?.Running != true && DateTimeOffset.UtcNow >= nextRecovery) { await Connect(); return; }
        if (!trustedDocument || web.CoreWebView2 == null || !Policy.IsWorkspace(web.Source?.AbsoluteUri ?? "", settings.Port)) return;
        int generation = sessionGeneration;
        observing = true;
        try
        {
            string text = await web.ExecuteScriptAsync("JSON.stringify({session:document.documentElement.dataset.session || '',activity:typeof activitySerial==='number'?activitySerial:0,theme:document.documentElement.dataset.theme})");
            if (generation != sessionGeneration || !CanAccess()) return;
            using var data = JsonDocument.Parse(JsonSerializer.Deserialize<string>(text)!);
            string? session = data.RootElement.GetProperty("session").GetString();
            int activity = data.RootElement.GetProperty("activity").GetInt32();
            if (activity != previousActivity && GetForegroundWindow() == Handle) RecordActivity();
            previousActivity = activity;
            string? theme = data.RootElement.GetProperty("theme").GetString();
            if (theme is "dark" or "light") {
                ApplyTheme(theme);
                if (theme != settings.Theme) { settings = settings with { Theme = theme }; settings.Save(settingsPath); }
            }
            if (session == "required" && DateTimeOffset.UtcNow >= nextRecovery) { await Connect(); return; }
            if (session is "ready" or "authenticated" or "unavailable") {
                notice.Visible = false; web.Visible = true;
            }
            status.Text = session == "ready" ? "Connected" : "Reconnecting…";
        }
        catch { if (!covered) status.Text = "Reconnecting…"; }
        finally { observing = false; }
    }

    private async Task ChooseConfig()
    {
        if (busy || !CanAccess()) return;
        using var pick = new OpenFileDialog { Title = "Select Tendril client configuration", Filter = "JSON configuration|*.json", CheckFileExists = true };
        if (pick.ShowDialog(this) != DialogResult.OK) return;
        if (!Policy.IsLocalFile(pick.FileName)) { ShowError("Select a configuration on a local drive."); return; }
        trustedDocument = false; notice.Visible = true; web.Visible = false;
        dashboard?.Dispose(); dashboard = null;
        settings = settings with { ClientConfig = pick.FileName }; settings.Save(settingsPath);
        await Connect();
    }

    private async Task OpenWeb()
    {
        if (busy || dashboard == null || !CanAccess()) return;
        int generation = sessionGeneration;
        busy = true;
        try
        {
            string link = await dashboard.Connect();
            if (generation != sessionGeneration || !CanAccess()) return;
            Process.Start(new ProcessStartInfo(link) { UseShellExecute = true });
        }
        catch { ShowError("Could not open the web interface. Reconnect the local workspace and try again."); }
        finally { busy = false; }
    }

    private void ShowError(string message)
    {
        if (IsDisposed) return;
        if (covered) return;
        status.Text = "Disconnected"; retry.Text = "Reconnect"; noticeText.Text = message; notice.Visible = true; notice.BringToFront();
    }

    private void ApplyTheme(string theme)
    {
        if (appliedTheme == theme) return;
        appliedTheme = theme;
        bool dark = theme == "dark";
        var background = dark ? Color.FromArgb(25, 36, 31) : Color.White;
        var foreground = dark ? Color.FromArgb(229, 238, 232) : Color.FromArgb(32, 43, 40);
        BackColor = notice.BackColor = web.DefaultBackgroundColor = background;
        noticeText.ForeColor = foreground;
        darkMode.Checked = dark;
        foreach (var strip in Controls.OfType<ToolStrip>()) {
            strip.BackColor = background; strip.ForeColor = foreground;
            strip.Renderer = new ToolStripProfessionalRenderer(new ThemeColors(dark));
            foreach (ToolStripItem item in strip.Items) {
                item.BackColor = background; item.ForeColor = foreground;
                if (item is ToolStripMenuItem menu) {
                    menu.DropDown.BackColor = background; menu.DropDown.ForeColor = foreground;
                    foreach (ToolStripItem child in menu.DropDownItems) { child.BackColor = background; child.ForeColor = foreground; }
                }
            }
        }
        foreach (var button in notice.Controls.OfType<Button>()) { button.BackColor = background; button.ForeColor = foreground; button.FlatStyle = FlatStyle.Flat; }
        if (IsHandleCreated) { int enabled = dark ? 1 : 0; DwmSetWindowAttribute(Handle, 20, ref enabled, sizeof(int)); }
    }

    protected override void OnHandleCreated(EventArgs e)
    {
        base.OnHandleCreated(e);
        sessionEvents = WindowsSession.WTSRegisterSessionNotification(Handle, 0);
        int dark = settings.Theme == "dark" ? 1 : 0;
        DwmSetWindowAttribute(Handle, 20, ref dark, sizeof(int));
    }

    [DllImport("dwmapi.dll")]
    private static extern int DwmSetWindowAttribute(IntPtr hwnd, int attribute, ref int value, int size);
    [DllImport("user32.dll")] private static extern IntPtr GetForegroundWindow();

    private sealed class ThemeColors(bool dark) : ProfessionalColorTable
    {
        private Color Surface => dark ? Color.FromArgb(25, 36, 31) : Color.White;
        private Color Hover => dark ? Color.FromArgb(42, 73, 55) : Color.FromArgb(232, 244, 236);
        public override Color ToolStripDropDownBackground => Surface;
        public override Color MenuItemSelected => Hover;
        public override Color MenuItemSelectedGradientBegin => Hover;
        public override Color MenuItemSelectedGradientEnd => Hover;
        public override Color MenuItemPressedGradientBegin => Hover;
        public override Color MenuItemPressedGradientEnd => Hover;
        public override Color MenuItemPressedGradientMiddle => Hover;
        public override Color ImageMarginGradientBegin => Surface;
        public override Color ImageMarginGradientMiddle => Surface;
        public override Color ImageMarginGradientEnd => Surface;
        public override Color MenuBorder => dark ? Color.FromArgb(52, 72, 60) : Color.FromArgb(223, 229, 225);
    }

    protected override void OnFormClosed(FormClosedEventArgs e)
    {
        if (!covered && lease != null) PersistLease();
        lifetime.Cancel(); activation?.Unregister(null); health.Stop(); health.Dispose();
        web.Dispose(); dashboard?.Dispose(); lifetime.Dispose(); base.OnFormClosed(e);
    }
}
