using System.Security.AccessControl;
using System.Security.Principal;
using System.Text.Json;

namespace Tendril.Management;

internal sealed record Settings(string ClientConfig = "", int Port = 9462, string Theme = "dark")
{
    public static string DefaultPath => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
        "Tendril", "Management", "settings.json");

    public static Settings Load(string path)
    {
        if (!File.Exists(path)) return new();
        if (new FileInfo(path).Length > 8192) throw new InvalidOperationException();
        var settings = JsonSerializer.Deserialize<Settings>(File.ReadAllText(path)) ?? throw new InvalidOperationException();
        if (settings.Port is < 1024 or > 65535 || settings.Theme is not ("dark" or "light") ||
            (settings.ClientConfig.Length != 0 && !Policy.IsLocalFile(settings.ClientConfig))) throw new InvalidOperationException();
        return settings;
    }

    public void Save(string path)
    {
        SecureDirectory(Path.GetDirectoryName(path)!);
        string temp = path + ".new";
        File.WriteAllText(temp, JsonSerializer.Serialize(this));
        File.Move(temp, path, true);
    }

    public static void SecureDirectory(string path)
    {
        if (!Policy.IsLocalFile(path)) throw new InvalidOperationException();
        for (var d = new DirectoryInfo(path); d != null; d = d.Parent)
            if (d.Exists && (d.Attributes & FileAttributes.ReparsePoint) != 0) throw new InvalidOperationException();
        var directory = Directory.CreateDirectory(path);
        var security = new DirectorySecurity();
        security.SetAccessRuleProtection(true, false);
        var user = WindowsIdentity.GetCurrent().User!;
        security.SetOwner(user);
        foreach (var sid in new[] { user, new SecurityIdentifier(WellKnownSidType.LocalSystemSid, null),
            new SecurityIdentifier(WellKnownSidType.BuiltinAdministratorsSid, null) })
            security.AddAccessRule(new FileSystemAccessRule(sid, FileSystemRights.FullControl,
                InheritanceFlags.ContainerInherit | InheritanceFlags.ObjectInherit, PropagationFlags.None, AccessControlType.Allow));
        directory.SetAccessControl(security);
    }
}
