using System.Security.Principal;

namespace Tendril.Management;

internal static class Program
{
    [STAThread]
    static void Main(string[] args)
    {
        ApplicationConfiguration.Initialize();
        try
        {
            string settingsPath = Settings.DefaultPath;
            if (args.Length != 0)
            {
                if (args.Length != 2 || args[0] != "--settings" || !Policy.IsLocalFile(args[1]))
                    throw new InvalidOperationException();
                settingsPath = Path.GetFullPath(args[1]);
            }
            string name = @"Local\Tendril.Management." + WindowsIdentity.GetCurrent().User!.Value;
            using var mutex = new Mutex(true, name, out bool first);
            using var activate = new EventWaitHandle(false, EventResetMode.AutoReset, name + ".Activate");
            if (!first) { activate.Set(); return; }
            try { Application.Run(new MainWindow(settingsPath, activate)); }
            finally { mutex.ReleaseMutex(); }
        }
        catch
        {
            MessageBox.Show("Tendril Management could not start. Check the installed files and your user profile permissions.",
                "Tendril Management", MessageBoxButtons.OK, MessageBoxIcon.Error);
        }
    }
}
