using System.Text.RegularExpressions;

namespace Tendril.Management;

internal static class Policy
{
    public static bool IsLocalFile(string path) =>
        !string.IsNullOrWhiteSpace(path) && path.Length > 3 && char.IsAsciiLetter(path[0]) &&
        path[1] == ':' && path[2] == '\\' && !path[3..].Contains(':') &&
        path.IndexOfAny(['\0', '\r', '\n', '"']) < 0 && Path.IsPathFullyQualified(path);

    public static bool IsLocalPage(string raw, int port) =>
        Uri.TryCreate(raw, UriKind.Absolute, out var uri) && uri.Scheme == "http" &&
        uri.Host == "127.0.0.1" && uri.Port == port && uri.UserInfo.Length == 0;

    public static bool IsLaunch(string raw, int port)
    {
        if (!IsLocalPage(raw, port)) return false;
        var uri = new Uri(raw);
        return uri.AbsolutePath == "/" &&
            Regex.IsMatch(uri.Fragment, @"\A#connect=[A-Za-z0-9_-]{43}\z") &&
            (uri.Query.Length == 0 || Regex.IsMatch(uri.Query, @"\A\?launch=[A-Za-z0-9_-]{43}\z"));
    }

    public static bool IsWorkspace(string raw, int port) =>
        IsLocalPage(raw, port) && new Uri(raw).AbsolutePath == "/";

    public static bool IsResource(string raw, int port) => IsLocalPage(raw, port) ||
        (raw.StartsWith("blob:", StringComparison.Ordinal) && IsLocalPage(raw[5..], port));
}
