using System.Diagnostics;
using System.Text.Json;

namespace Tendril.Management;

internal sealed class DashboardSession : IDisposable
{
    private Process? companion;
    private ChildJob? job;
    private readonly Settings settings;
    private readonly string state;
    private readonly CancellationToken token;
    public bool Running => companion != null && !companion.HasExited;

    public DashboardSession(Settings settings, string state, CancellationToken token)
    { this.settings = settings; this.state = state; this.token = token; }

    private static ProcessStartInfo StartInfo(string name, params string[] args)
    {
        var start = new ProcessStartInfo(Path.Combine(AppContext.BaseDirectory, name)) {
            UseShellExecute = false, CreateNoWindow = true, WindowStyle = ProcessWindowStyle.Hidden,
            RedirectStandardOutput = true, RedirectStandardError = true, RedirectStandardInput = true,
            WorkingDirectory = AppContext.BaseDirectory };
        foreach (string arg in args) start.ArgumentList.Add(arg);
        return start;
    }

    public async Task<string> Connect()
    {
        token.ThrowIfCancellationRequested();
        if (!Policy.IsLocalFile(settings.ClientConfig) || !File.Exists(settings.ClientConfig))
            throw new InvalidOperationException("Choose an existing Tendril client configuration first.");
        if (companion == null)
        {
            Settings.SecureDirectory(state);
            job = new ChildJob();
            companion = Process.Start(StartInfo("tendril-dashboard.exe", "-config", settings.ClientConfig,
                "-listen", $"127.0.0.1:{settings.Port}", "-state-dir", state)) ?? throw new InvalidOperationException();
            try { job.Add(companion); }
            catch { companion.Kill(); throw; }
            companion.StandardInput.Close();
            // Never persist or display raw helper output; it can contain local references.
            companion.OutputDataReceived += (_, _) => { };
            companion.ErrorDataReceived += (_, _) => { };
            companion.BeginOutputReadLine(); companion.BeginErrorReadLine();
        }
        var waiting = Stopwatch.StartNew();
        for (int attempt = 0; attempt < 30 && waiting.Elapsed < TimeSpan.FromSeconds(20); attempt++)
        {
            token.ThrowIfCancellationRequested();
            if (!Running) throw new InvalidOperationException("The local companion could not start. Check the client configuration, port and permissions.");
            string? link = await LaunchTicket();
            if (link != null && Running) return link;
            await Task.Delay(250, token);
        }
        throw new InvalidOperationException("The local companion did not become ready. No command was submitted; retry when the connection is available.");
    }

    private async Task<string?> LaunchTicket()
    {
        using var helper = Process.Start(StartInfo("tendril.exe", "dashboard-launch", "-state", state,
            "-port", settings.Port.ToString(), "-open=false")) ?? throw new InvalidOperationException();
        try { (job ?? throw new OperationCanceledException()).Add(helper); }
        catch { if (!helper.HasExited) helper.Kill(); throw; }
        helper.StandardInput.Close();
        using var deadline = CancellationTokenSource.CreateLinkedTokenSource(token);
        deadline.CancelAfter(TimeSpan.FromSeconds(5));
        try
        {
            var output = helper.StandardOutput.ReadToEndAsync(deadline.Token);
            var errors = helper.StandardError.ReadToEndAsync(deadline.Token);
            await helper.WaitForExitAsync(deadline.Token);
            string raw = await output;
            await errors;
            if (helper.ExitCode != 0 || raw.Length > 8192) return null;
            using var data = JsonDocument.Parse(raw);
            string? url = data.RootElement.GetProperty("url").GetString();
            return url != null && Policy.IsLaunch(url, settings.Port) ? url : null;
        }
        catch (OperationCanceledException)
        {
            if (!helper.HasExited) helper.Kill();
            token.ThrowIfCancellationRequested();
            return null;
        }
    }

    public void Dispose()
    {
        // Closing the desktop does not cancel broker-owned accepted commands.
        job?.Dispose(); job = null;
        companion?.Dispose(); companion = null;
    }
}
