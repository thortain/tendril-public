using System.Diagnostics;
using System.Runtime.InteropServices;

namespace Tendril.Management;

internal static class WindowsSession
{
    internal readonly record struct Snapshot(bool Unlocked, long Logon, bool Locked);

    // Prefix of WTSINFOEXW / WTSINFOEX_LEVEL1_W through LogonTime. Keeping
    // the nested structure preserves the SDK's x64 alignment of the union.
    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    private struct SessionInfo {
        public uint SessionId;
        public int State, Flags;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 33)] public string Station;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 21)] public string User;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 18)] public string Domain;
        public long LogonTime;
    }
    [StructLayout(LayoutKind.Sequential)]
    private struct SessionInfoEx { public uint Level; public SessionInfo Info; }

    public static Snapshot Read()
    {
        using var process = Process.GetCurrentProcess();
        if (!WTSQuerySessionInformationW(IntPtr.Zero, process.SessionId, 25, out var buffer, out var size)) return default;
        try {
            if (size < Marshal.SizeOf<SessionInfoEx>()) return default;
            var data = Marshal.PtrToStructure<SessionInfoEx>(buffer);
            if (data.Level != 1 || data.Info.SessionId != process.SessionId || data.Info.LogonTime <= 0) return default;
            return new(data.Info.State == 0 && data.Info.Flags == 1, data.Info.LogonTime, data.Info.Flags == 0);
        }
        finally { WTSFreeMemory(buffer); }
    }

    [DllImport("wtsapi32.dll")] private static extern bool WTSQuerySessionInformationW(IntPtr server, int sessionId, int infoClass, out IntPtr buffer, out int size);
    [DllImport("wtsapi32.dll")] private static extern void WTSFreeMemory(IntPtr buffer);
    [DllImport("wtsapi32.dll")] internal static extern bool WTSRegisterSessionNotification(IntPtr window, uint flags);
    [DllImport("wtsapi32.dll")] internal static extern bool WTSUnRegisterSessionNotification(IntPtr window);
}
