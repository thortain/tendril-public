using System.Diagnostics;

namespace Tendril.Management;

// Only this separate test assembly substitutes the Windows session source.
// The package never includes this executable. All requests go to the Go
// acceptance test's disposable broker on a separate port and profile.
internal static class WindowsSession
{
    internal readonly record struct Snapshot(bool Unlocked, long Logon, bool Locked);
    internal static bool Locked;
    private static readonly long Logon = DateTimeOffset.UtcNow.AddMinutes(-2).ToFileTime();
    public static Snapshot Read() => new(!Locked, Logon, Locked);
    public static bool WTSRegisterSessionNotification(IntPtr window, uint flags) => true;
    public static bool WTSUnRegisterSessionNotification(IntPtr window) => true;
}

internal static class Program
{
    [STAThread]
    static int Main(string[] args)
    {
        if (args.Length != 2 || !int.TryParse(args[1], out int port)) return 2;
        string root = Path.GetDirectoryName(Path.GetFullPath(args[0]))!;
        if (!File.Exists(Path.Combine(root, "disposable-session-fixture"))) return 2;
        ApplicationConfiguration.Initialize();
        string settings = Path.Combine(root, "native-profile", "settings.json");
        new Settings(args[0], port).Save(settings);
        using var activate = new EventWaitHandle(false, EventResetMode.AutoReset);
        using var form = new MainWindow(settings, activate);
        form.Opacity = 0; form.ShowInTaskbar = false; form.StartPosition = FormStartPosition.Manual;
        form.Location = new Point(-30000, -30000);
        int result = 1;
        form.Shown += async (_, _) => {
            try { await form.CheckRecovery(); result = 0; }
            catch (Exception ex) { Console.Error.WriteLine(ex.Message); }
            finally { form.Close(); }
        };
        Application.Run(form);
        return result;
    }
}

internal sealed partial class MainWindow
{
    protected override bool ShowWithoutActivation => true;

    private async Task WaitFor(Func<Task<bool>> predicate, string condition)
    {
        var elapsed = Stopwatch.StartNew();
        while (elapsed.Elapsed < TimeSpan.FromSeconds(35)) {
            if (await predicate()) return;
            await Task.Delay(150);
        }
        throw new InvalidOperationException("Timed out waiting for " + condition);
    }

    private async Task<bool> Ready() => !covered && !busy && web.Visible && trustedDocument &&
        await web.ExecuteScriptAsync("document.documentElement.dataset.session === 'ready'") == "true";

    private void SimulateWindowsLock(bool locked)
    {
        WindowsSession.Locked = locked;
        using var process = Process.GetCurrentProcess();
        var change = Message.Create(Handle, 0x02b1, locked ? 7 : 8, process.SessionId);
        WndProc(ref change);
    }

    internal async Task CheckRecovery()
    {
        await WaitFor(Ready, "desktop sign-in");
        await web.ExecuteScriptAsync("window.fixtureDocument = true; location.hash = 'jobs'; document.querySelector('.job-open').click()");
        const string sameJob = "window.fixtureDocument === true && state.selectedJob?.job_id === 'retained-fixture' && document.querySelector('#job-dialog').open";
        await WaitFor(async () => await web.ExecuteScriptAsync(sameJob) == "true", "open retained job");
        string origin = $"http://127.0.0.1:{settings.Port}";
        var manager = web.CoreWebView2.CookieManager;
        var cookieName = "tendril_session_" + settings.Port;
        async Task<string?> Cookie() => (await manager.GetCookiesAsync(origin)).FirstOrDefault(c => c.Name == cookieName)?.Value;

        var original = await Cookie() ?? throw new InvalidOperationException("Missing fixture cookie");
        manager.DeleteCookies(cookieName, origin);
        await WaitFor(async () => await Ready() && await Cookie() is string value && value != original, "automatic native ticket recovery");
        if (await web.ExecuteScriptAsync(sameJob) != "true") throw new InvalidOperationException("Cookie recovery lost the open job");

        var beforeLock = await Cookie();
        SimulateWindowsLock(true);
        await Connect();
        if (!covered || web.Visible || dashboard != null) throw new InvalidOperationException("Locked workspace still accessible");
        SimulateWindowsLock(false);
        await WaitFor(async () => await Ready() && await Cookie() is string value && value != beforeLock, "verified unlock");
        if (await web.ExecuteScriptAsync(sameJob) != "true") throw new InvalidOperationException("Unlock lost the open job");

        using var client = new HttpClient(new HttpClientHandler { UseProxy = false, UseCookies = false });
        using var request = new HttpRequestMessage(HttpMethod.Get, origin + "/api/devices");
        request.Headers.Add("Cookie", cookieName + "=" + beforeLock);
        using var response = await client.SendAsync(request);
        if ((int)response.StatusCode != 401) throw new InvalidOperationException("Pre-lock cookie remained usable");
        Console.WriteLine("PASS: native automatic renewal, covered and revoked on simulated lock, same job after simulated unlock");
    }
}
