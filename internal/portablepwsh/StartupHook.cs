using System;
using System.ComponentModel;
using System.Runtime.InteropServices;

// Runs inside Gormlin's own pwsh before any managed code. PowerShell opens
// HKEY_CURRENT_USER\Environment while it starts and gives up when that key is
// denied, as it is in the Project sandbox. When GORMLIN_HKCU_KEY names a key,
// this process sees that empty key as HKEY_CURRENT_USER instead. This is
// compatibility only: the sandbox's denial is the protection.
internal static class StartupHook
{
    private const int KeyRead = 0x20019;
    private static bool done;

    [DllImport("advapi32.dll", CharSet = CharSet.Unicode, ExactSpelling = true)]
    private static extern int RegOpenKeyExW(IntPtr key, string subKey, int options, int access, out IntPtr result);

    [DllImport("advapi32.dll", ExactSpelling = true)]
    private static extern int RegOverridePredefKey(IntPtr key, IntPtr replacement);

    internal static void Initialize()
    {
        string name = Environment.GetEnvironmentVariable("GORMLIN_HKCU_KEY");
        if (done || string.IsNullOrEmpty(name)) return;
        done = true;
        IntPtr currentUser = new IntPtr(unchecked((int)0x80000001));
        int code = RegOpenKeyExW(currentUser, name, 0, KeyRead, out IntPtr empty);
        if (code == 0) code = RegOverridePredefKey(currentUser, empty);
        // PowerShell may still start; if it does not, this line says why.
        if (code != 0) Console.Error.WriteLine("Gormlin startup hook: HKEY_CURRENT_USER\\" + name + " could not be used: " + new Win32Exception(code).Message);
    }
}
