// Built by Windows PowerShell 5.1 / .NET Framework, not PowerShell 7.
using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Text.RegularExpressions;
using System.Web.Script.Serialization;

internal static class GormlinLauncher
{
    private sealed class Failure : Exception { public Failure(string text) : base(text) { } }
    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool AttachConsole(uint processId);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern int MessageBox(IntPtr window, string text, string title, uint flags);

    private static void Plain(string path)
    {
        string current = Path.GetFullPath(path);
        while (!String.IsNullOrEmpty(current))
        {
            if ((File.Exists(current) || Directory.Exists(current)) &&
                (File.GetAttributes(current) & FileAttributes.ReparsePoint) != 0)
                throw new Failure("Runtime paths cannot contain links or junctions.");
            DirectoryInfo parent = Directory.GetParent(current);
            current = parent == null ? null : parent.FullName;
        }
    }

    private static string Root(string value)
    {
        if (!Regex.IsMatch(value, @"^(?:[A-Za-z]:[\\/]|\\\\[^\\]+\\[^\\]+\\)") || value.StartsWith(@"\\?\"))
            throw new Failure("The launcher requires an absolute runtime directory.");
        string root = Path.GetFullPath(value).TrimEnd('\\', '/');
        if (root.Equals(Path.GetPathRoot(root).TrimEnd('\\', '/'), StringComparison.OrdinalIgnoreCase))
            throw new Failure("A volume/share root is not a runtime directory.");
        Plain(root);
        return root;
    }

    private static string Text(Dictionary<string, object> value, string key)
    {
        object item;
        return value.TryGetValue(key, out item) ? item as string : null;
    }

    private static string SelectedExecutable(string root)
    {
        string pointer = Path.Combine(root, "current.json");
        Plain(pointer);
        if (!File.Exists(pointer) || new FileInfo(pointer).Length > 65536)
            throw new Failure("The runtime selection is missing or invalid. Reinstall the package.");
        string json;
        using (var stream = new FileStream(pointer, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete))
        using (var reader = new StreamReader(stream, Encoding.UTF8)) { json = reader.ReadToEnd(); }
        var serializer = new JavaScriptSerializer { MaxJsonLength = 65536, RecursionLimit = 12 };
        var selected = serializer.DeserializeObject(json) as Dictionary<string, object>;
        object schemaValue;
        if (selected == null || !selected.TryGetValue("schema", out schemaValue) || !(schemaValue is int))
            throw new Failure("Invalid runtime selection schema.");
        int schema = (int)schemaValue;
        string version = Text(selected, "version");
        string name = Text(selected, "executable");
        if ((schema != 1 && schema != 2) || String.IsNullOrEmpty(version) ||
            !Regex.IsMatch(version, @"^[0-9A-Za-z][0-9A-Za-z.+_-]{0,127}$") || version.EndsWith(".") ||
            Regex.IsMatch(version, @"^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:\.|$)", RegexOptions.IgnoreCase) ||
            String.IsNullOrEmpty(Text(selected, "buildVersion")) || (name != null && name != "gormlin.exe"))
            throw new Failure("Invalid Windows runtime target.");
        string exe = Path.GetFullPath(Path.Combine(root, "versions", version, "gormlin.exe"));
        if (!exe.StartsWith(root + "\\", StringComparison.OrdinalIgnoreCase))
            throw new Failure("Runtime target escaped its root.");
        Plain(exe);
        if (!File.Exists(exe)) throw new Failure("The selected executable is missing. Reinstall the package.");
        if (schema == 2)
        {
            if (name != "gormlin.exe") throw new Failure("The selected executable name is invalid.");
            string expected = Text(selected, "executableSha256");
            if (expected == null || !Regex.IsMatch(expected, "^[a-fA-F0-9]{64}$"))
                throw new Failure("The selected executable has no qualified identity.");
            using (var hash = SHA256.Create())
            using (var stream = File.OpenRead(exe))
            {
                string actual = BitConverter.ToString(hash.ComputeHash(stream)).Replace("-", "");
                if (!actual.Equals(expected, StringComparison.OrdinalIgnoreCase))
                    throw new Failure("The selected executable has changed. Its content was preserved; reinstall to inspect it.");
            }
        }
        return exe;
    }

    // CommandLineToArgvW-compatible quoting, including empty strings and final
    // backslashes. Never concatenate raw application operands into a command.
    private static string Quote(string value)
    {
        var result = new StringBuilder("\"");
        int slashes = 0;
        foreach (char c in value)
        {
            if (c == '\\') { slashes++; continue; }
            result.Append('\\', c == '"' ? slashes * 2 + 1 : slashes);
            result.Append(c);
            slashes = 0;
        }
        result.Append('\\', slashes * 2);
        return result.Append('"').ToString();
    }

    private static int Run(string executable, string[] args, string directory)
    {
        var quoted = new List<string>();
        foreach (string arg in args) quoted.Add(Quote(arg));
        var start = new ProcessStartInfo(executable, String.Join(" ", quoted.ToArray()))
        { UseShellExecute = false, WorkingDirectory = directory, CreateNoWindow = true };
        using (Process child = Process.Start(start))
        {
            if (child == null) throw new Failure("The runtime process was not created.");
            child.WaitForExit();
            return child.ExitCode;
        }
    }

    private static int Rollback(string root, string argument)
    {
        string helper = Path.GetFullPath(Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "..", "windows-stage-update.ps1"));
        Plain(helper);
        if (!File.Exists(helper)) throw new Failure("The packaged runtime update helper is missing.");
        string system = Environment.GetFolderPath(Environment.SpecialFolder.System);
        string powershell = Path.Combine(system, "WindowsPowerShell", "v1.0", "powershell.exe");
        var args = new List<string> { "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", helper, "-RuntimeRoot", root, "-Rollback" };
        if (argument.StartsWith("--rollback-runtime=", StringComparison.Ordinal))
        {
            string version = argument.Substring("--rollback-runtime=".Length);
            if (version.Length == 0) throw new Failure("An exact rollback target cannot be empty.");
            args.Add("-Version"); args.Add(version);
        }
        return Run(powershell, args.ToArray(), root);
    }

    [STAThread]
    public static int Main(string[] args)
    {
        bool terminal = args.Length > 1 && args[1] == "--terminal";
        if (terminal) AttachConsole(unchecked((uint)-1));
        try
        {
            if (args.Length == 0) throw new Failure("The shortcut is missing its runtime root. Reinstall the package.");
            string root = Root(args[0]);
            int first = terminal ? 2 : 1;
            var forwarded = new string[args.Length - first];
            Array.Copy(args, first, forwarded, 0, forwarded.Length);
            if (forwarded.Length == 1 && forwarded[0] == "--runtime-help")
            {
                string help = "Windows runtime: --rollback-runtime swaps current/previous; --rollback-runtime=VERSION safely retries an exact target. A pending rollback completes before a new bare swap. See the package README.";
                if (terminal) Console.WriteLine(help); else MessageBox(IntPtr.Zero, help, "Gormlin runtime", 0);
                return 0;
            }
            bool rollback = forwarded.Length > 0 && (forwarded[0] == "--rollback-runtime" || forwarded[0].StartsWith("--rollback-runtime=", StringComparison.Ordinal));
            if (rollback && forwarded.Length != 1) throw new Failure("Rollback accepts only its optional =VERSION target.");
            int code;
            if (rollback) code = Rollback(root, forwarded[0]);
            else
            {
                string executable = SelectedExecutable(root);
                code = Run(executable, forwarded, terminal ? Environment.CurrentDirectory : Path.GetDirectoryName(executable));
            }
            if (!terminal && code != 0) MessageBox(IntPtr.Zero, "Gormlin exited with code " + code + ". See runtime diagnostics or reinstall the package.", "Gormlin could not complete", 0x10);
            return code;
        }
        catch (Exception error)
        {
            // Do not echo untrusted JSON, command arguments, or exception bodies.
            string cause = error is Failure ? error.Message : "Runtime launch failed (" + error.GetType().Name + "). Check the installation and its access permissions.";
            if (terminal) Console.Error.WriteLine(cause); else MessageBox(IntPtr.Zero, cause, "Gormlin could not start", 0x10);
            return 1;
        }
    }
}
