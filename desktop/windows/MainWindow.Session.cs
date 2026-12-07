using System.Diagnostics;
using Windows.Security.Credentials.UI;

namespace Tendril.Management;

internal sealed partial class MainWindow
{
    private readonly Button retry = new() { Text = "Reconnect", Dock = DockStyle.Bottom, Height = 44 };
    private OperatorLease? lease;
    private string LeasePath => Path.Combine(profile, "operator-session.json");
    private bool sessionEvents, covered, observedWindowsLock, trustedDocument, observing, verifying;
    private int sessionGeneration, previousActivity;
    private DateTimeOffset savedActivity, nextRecovery;

    private bool CanAccess()
    {
        var os = WindowsSession.Read();
        if (os.Logon > 0 && lease?.Logon != os.Logon)
            lease = OperatorLease.Load(LeasePath, os.Logon);
        if (!sessionEvents || !os.Unlocked || lease == null || !lease.Allows(DateTimeOffset.UtcNow)) {
            if (os.Locked) observedWindowsLock = true;
            CoverWorkspace();
            return false;
        }
        return !covered;
    }

    private void PersistLease()
    {
        try { lease?.Save(LeasePath); savedActivity = DateTimeOffset.UtcNow; }
        catch { status.Text = "Session state could not be saved"; }
    }

    private void RecordActivity()
    {
        if (lease == null || covered) return;
        var now = DateTimeOffset.UtcNow;
        lease = lease.Touch(now);
        if (now - savedActivity >= TimeSpan.FromMinutes(1)) PersistLease();
    }

    private void CoverWorkspace()
    {
        if (covered || IsDisposed) return;
        covered = true; ++sessionGeneration;
        lease = lease?.Lock(); PersistLease();
        // Tear down this companion's authentication, including external browser
        // cookies and pending launch tickets. Retained work belongs to the broker.
        notice.Visible = true; notice.BringToFront(); web.Visible = false;
        dashboard?.Dispose(); dashboard = null;
        noticeText.Text = "Workspace locked"; status.Text = "Locked";
        retry.Text = "Unlock with Windows Hello";
    }

    private async Task VerifyOperator()
    {
        if (verifying || !sessionEvents || !covered) return;
        var os = WindowsSession.Read();
        if (!os.Unlocked || os.Logon <= 0) return;
        verifying = true;
        int generation = sessionGeneration;
        try {
            if (await UserConsentVerifier.CheckAvailabilityAsync() == UserConsentVerifierAvailability.Available) {
                var result = await UserConsentVerifierInterop.RequestVerificationForWindowAsync(Handle, "Unlock Tendril Management");
                if (result != UserConsentVerificationResult.Verified) return;
                if (generation == sessionGeneration) await ResumeVerified(os.Logon);
            } else {
                noticeText.Text = "Windows Hello is unavailable. Lock and unlock Windows to continue.";
            }
        }
        catch { noticeText.Text = "Lock and unlock Windows to continue."; }
        finally { verifying = false; }
    }

    private async Task ResumeVerified(long logon)
    {
        if (lifetime.IsCancellationRequested || !sessionEvents) return;
        var os = WindowsSession.Read();
        if (!os.Unlocked || os.Logon != logon || logon <= 0) return;
        lease = OperatorLease.ForLogon(logon).Verify(DateTimeOffset.UtcNow);
        PersistLease(); covered = false; observedWindowsLock = false; ++sessionGeneration;
        retry.Text = "Reconnect"; noticeText.Text = "Connecting…"; nextRecovery = DateTimeOffset.MinValue;
        await Connect();
    }

    protected override void WndProc(ref Message message)
    {
        const int sessionChanged = 0x02b1, endSession = 0x0016;
        if (message.Msg == sessionChanged && sessionEvents && !IsDisposed) {
            using var process = Process.GetCurrentProcess();
            if (message.LParam.ToInt64() == process.SessionId) {
                var os = WindowsSession.Read();
                switch (message.WParam.ToInt32()) {
                    case 2: case 4: case 6: case 7: // disconnect, logoff, lock
                        ++sessionGeneration;
                        if (os.Locked) observedWindowsLock = true;
                        CoverWorkspace();
                        break;
                    case 8 when os.Unlocked && observedWindowsLock:
                        observedWindowsLock = false;
                        int generation = sessionGeneration;
                        BeginInvoke(async () => { if (generation == sessionGeneration) await ResumeVerified(os.Logon); });
                        break;
                }
            }
        }
        if (message.Msg == endSession && message.WParam != IntPtr.Zero) CoverWorkspace();
        base.WndProc(ref message);
    }

    protected override void OnHandleDestroyed(EventArgs e)
    {
        if (sessionEvents) WindowsSession.WTSUnRegisterSessionNotification(Handle);
        sessionEvents = false;
        base.OnHandleDestroyed(e);
    }
}
