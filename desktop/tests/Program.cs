using System.Security.AccessControl;
using System.Security.Principal;
using Tendril.Management;

void Check(bool passed, string requirement)
{ if (!passed) throw new Exception(requirement); }
string ticket = new('A', 43);
Check(Policy.IsWorkspace("http://127.0.0.1:9462/#jobs", 9462) &&
    !Policy.IsWorkspace("http://127.0.0.1:9462/api/jobs", 9462), "ticket delivery limited to the workspace document");
var now = DateTimeOffset.UtcNow;
long logon = now.AddMinutes(-15).ToFileTime();
var lease = OperatorLease.ForLogon(logon);
Check(lease.Allows(now), "recent Windows logon");
Check(!lease.Allows(lease.LastActivity.AddHours(1)), "idle boundary");
Check(!lease.Touch(now.AddHours(1)).Allows(now.AddHours(1)), "activity cannot revive an expired lease");
var activeLease = lease;
for (int i = 1; i <= 47; i++) activeLease = activeLease.Touch(lease.Verified.AddMinutes(30*i));
Check(activeLease.Allows(lease.Verified.AddHours(23.99)) && !activeLease.Allows(lease.Verified.AddHours(24)), "overall boundary even when active");
Check(!lease.Lock().Allows(now) && lease.Lock().Verify(now).Allows(now), "locked until verified");
Check(Policy.IsLaunch($"http://127.0.0.1:9462/?launch={ticket}#connect={ticket}", 9462), "valid launch");
foreach (string raw in new[] {
    $"http://127.0.0.1:9463/#connect={ticket}", $"https://127.0.0.1:9462/#connect={ticket}",
    $"http://127.0.0.1:9462.evil.invalid/#connect={ticket}", $"http://user@127.0.0.1:9462/#connect={ticket}",
    $"http://localhost:9462/#connect={ticket}", $"http://127.0.0.1:9462/api/launch#connect={ticket}",
    $"http://127.0.0.1:9462/?token={ticket}#connect={ticket}", "file:///C:/example.html",
    "javascript:alert(1)", $"http://127.0.0.1:9462/#connect={ticket}&other=1" })
    Check(!Policy.IsLaunch(raw, 9462), "reject foreign or malformed launch");
Check(Policy.IsLocalPage("http://127.0.0.1:9462/#jobs", 9462), "local navigation");
Check(Policy.IsResource("blob:http://127.0.0.1:9462/example", 9462), "local download");
Check(!Policy.IsResource("blob:https://example.invalid/example", 9462), "foreign blob rejected");
Check(!Policy.IsResource("https://example.invalid/", 9462), "external network rejected");
foreach (string raw in new[] { @"\\server\share\client.json", @"C:client.json", @"\\?\C:\client.json", @"C:\client.json:stream", "C:\\bad\nfile" })
    Check(!Policy.IsLocalFile(raw), "reject nonlocal configuration reference");
Check(Policy.IsLocalFile(@"C:\Program Data\Tendril\client.json"), "configuration path with spaces");
string scratch = Path.Combine(Path.GetTempPath(), "tendril-desktop-check-" + Guid.NewGuid().ToString("N"));
try
{
    string path = Path.Combine(scratch, "settings.json");
    new Settings(@"C:\Example\client.json", 9472).Save(path);
    var leasePath = Path.Combine(scratch, "lease.json");
    try {
        lease.Lock().Save(leasePath);
        Check(!OperatorLease.Load(leasePath, logon).Allows(now), "reopening cannot clear the lock");
        long nextLogon = now.ToFileTime();
        Check(OperatorLease.Load(leasePath, nextLogon).Verified == DateTimeOffset.FromFileTime(nextLogon), "new logon has its own verification time");
        File.WriteAllText(leasePath, "invalid");
        Check(!OperatorLease.Load(leasePath, logon).Allows(now), "corrupt lease fails closed");
    } finally { File.Delete(leasePath); }
    Check(Settings.Load(path) == new Settings(@"C:\Example\client.json", 9472), "persisted settings readback");
    var acl = new DirectoryInfo(scratch).GetAccessControl();
    Check(acl.AreAccessRulesProtected, "private directory inheritance");
    var allowed = new HashSet<string> { WindowsIdentity.GetCurrent().User!.Value, "S-1-5-18", "S-1-5-32-544" };
    foreach (FileSystemAccessRule rule in acl.GetAccessRules(true, true, typeof(SecurityIdentifier)))
        Check(rule.AccessControlType == AccessControlType.Allow && allowed.Contains(rule.IdentityReference.Value), "private directory principals");
    File.WriteAllText(path, "{\"ClientConfig\":\"\",\"Port\":80}");
    bool rejected = false;
    try { Settings.Load(path); } catch (InvalidOperationException) { rejected = true; }
    Check(rejected, "invalid saved listener rejected");
}
finally
{
    if (Directory.Exists(scratch))
    {
        File.Delete(Path.Combine(scratch, "settings.json"));
        Directory.Delete(scratch);
    }
}
Console.WriteLine("PASS: desktop origin, Windows lease expiry and revocation, settings and private ACLs");
