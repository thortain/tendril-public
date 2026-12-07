using System.Text.Json;

namespace Tendril.Management;

// Only timestamps are persisted, in the protected per-user directory. A new
// Windows logon cannot inherit verification from a previous logon or reboot.
internal sealed record OperatorLease(long Logon, DateTimeOffset Verified, DateTimeOffset LastActivity)
{
    public static OperatorLease ForLogon(long logon) =>
        new(logon, DateTimeOffset.FromFileTime(logon), DateTimeOffset.FromFileTime(logon));

    public bool Allows(DateTimeOffset now) => now >= Verified && now >= LastActivity &&
        now - Verified < TimeSpan.FromHours(24) && now - LastActivity < TimeSpan.FromHours(1);

    public OperatorLease Touch(DateTimeOffset now) => Allows(now) ? this with { LastActivity = now } : this;
    public OperatorLease Lock() => this with { Verified = DateTimeOffset.MinValue, LastActivity = DateTimeOffset.MinValue };
    public OperatorLease Verify(DateTimeOffset now) => this with { Verified = now, LastActivity = now };

    public static OperatorLease Load(string path, long logon)
    {
        var fresh = ForLogon(logon);
        try {
            if (!File.Exists(path)) return fresh;
            if (new FileInfo(path).Length > 1024) return fresh.Lock();
            var saved = JsonSerializer.Deserialize<OperatorLease>(File.ReadAllText(path));
            if (saved == null || saved.Logon <= 0) return fresh.Lock();
            return saved.Logon == logon ? saved : fresh;
        }
        catch { return fresh.Lock(); }
    }

    public void Save(string path)
    {
        string temp = path + ".new";
        File.WriteAllText(temp, JsonSerializer.Serialize(this));
        File.Move(temp, path, true);
    }
}
