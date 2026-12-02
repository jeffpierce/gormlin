# Helper for tools/build.ps1: finds a frontend\node_modules (or a frontend) that
# a junction or symbolic link places outside this checkout. npm ci deletes the
# contents of node_modules and follows such a link into its target, so it would
# delete another checkout's modules (gormlin_bugs:576).
#
# Inside or outside is decided only by the OS: each path is opened with
# CreateFileW (following every reparse point) and named by
# GetFinalPathNameByHandleW, then the two final paths are compared exactly
# (Ordinal, case-sensitive) at a separator boundary. No string normalization
# decides it: GetFullPath drops a trailing dot or space the OS keeps, and
# a case-insensitive compare is wrong in a case-sensitive directory (both seen
# in review of d838b8054), and EvalSymlinks-style resolution can return a
# junction's own path (gormlin_bugs:572). A path that is or sits behind a link
# and that the OS cannot open (dangling, access denied, ...) is refused: fail
# closed. The link's .Target is read only for the ERROR and INFO text.

$buildFinalPathSource = @'
using System;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Text;
using Microsoft.Win32.SafeHandles;

public static class GormlinBuildFinalPath {
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    static extern SafeFileHandle CreateFileW(string name, uint access, uint share, IntPtr security, uint disposition, uint flags, IntPtr template);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    static extern uint GetFinalPathNameByHandleW(SafeFileHandle handle, StringBuilder buffer, uint length, uint flags);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    static extern uint GetFileAttributesW(string name);

    // EntryExists reports whether the path itself exists, without following a
    // final link (a dangling link exists).
    public static bool EntryExists(string path) {
        return GetFileAttributesW(path) != 0xFFFFFFFF;
    }

    // Get opens the path following every reparse point and returns the final
    // path the OS reached, with \\?\ dropped (\\?\UNC\ becomes \\).
    public static string Get(string path) {
        // access 0, share read|write|delete, OPEN_EXISTING, FILE_FLAG_BACKUP_SEMANTICS (opens a directory)
        using (SafeFileHandle h = CreateFileW(path, 0, 7, IntPtr.Zero, 3, 0x02000000, IntPtr.Zero)) {
            if (h.IsInvalid) { throw new Win32Exception(Marshal.GetLastWin32Error()); }
            StringBuilder sb = new StringBuilder(1024);
            uint n = GetFinalPathNameByHandleW(h, sb, (uint)sb.Capacity, 0);
            if (n >= sb.Capacity) {
                sb = new StringBuilder((int)n + 1);
                n = GetFinalPathNameByHandleW(h, sb, (uint)sb.Capacity, 0);
            }
            if (n == 0 || n >= sb.Capacity) { throw new Win32Exception(Marshal.GetLastWin32Error()); }
            string s = sb.ToString(0, (int)n);
            if (s.StartsWith(@"\\?\UNC\", StringComparison.Ordinal)) { return @"\\" + s.Substring(8); }
            if (s.StartsWith(@"\\?\", StringComparison.Ordinal)) { return s.Substring(4); }
            return s;
        }
    }
}
'@
if (-not ('GormlinBuildFinalPath' -as [type])) { Add-Type -TypeDefinition $buildFinalPathSource }

# Get-BuildFinalPath returns @{ Path = final path } or @{ Error = OS error text }.
function Get-BuildFinalPath {
    param([Parameter(Mandatory)] [string]$Path)
    try { return @{ Path = [GormlinBuildFinalPath]::Get($Path); Error = $null } }
    catch {
        $e = $_.Exception
        while ($e.InnerException) { $e = $e.InnerException }
        $code = if ($e -is [ComponentModel.Win32Exception]) { " (win32 error $($e.NativeErrorCode))" } else { '' }
        return @{ Path = $null; Error = "$($e.Message)$code" }
    }
}

# Get-BuildLinkText returns the link's own target text for the log, or $null
# when the path is not a link. 5.1 returns string[], 7 a string.
function Get-BuildLinkText {
    param($Item)
    if (-not $Item -or ($Item.Attributes -band [IO.FileAttributes]::ReparsePoint) -eq 0) { return $null }
    $raw = @($Item.Target) | Where-Object { -not [string]::IsNullOrWhiteSpace($_) } | Select-Object -First 1
    if ($raw) { return "$raw" }
    return $null
}

function Test-BuildPathWithin {
    param([string]$Root, [string]$Path)
    $r = $Root.TrimEnd('\')
    return $Path.Equals($r, [StringComparison]::Ordinal) -or
        $Path.StartsWith($r + '\', [StringComparison]::Ordinal)
}

function New-BuildModulesRefusal {
    param([string]$Link, [bool]$Frontend, [string]$RealTarget, [string]$Checkout, [string]$Reason)
    $item = Get-Item -LiteralPath $Link -Force -ErrorAction SilentlyContinue
    $text = Get-BuildLinkText -Item $item
    $type = if ($text) { "$($item.LinkType)" } else { 'link chain' }
    if (-not $type) { $type = 'reparse point' }
    if (-not $text) { $text = $RealTarget }
    return [pscustomobject]@{ Link = $Link; LinkType = $type; Target = $text; RealTarget = $RealTarget; Frontend = $Frontend; Reason = $Reason; Checkout = $Checkout }
}

# Get-ExternalFrontendModulesLink returns $null when npm ci may run as it always
# has: frontend is inside this checkout and node_modules is a real directory,
# is missing, or is linked to a place inside it. Otherwise it returns the link
# to refuse. Frontend=$true means frontend itself resolves outside (or cannot
# be resolved): npm ci and npm run build would write into another place, and
# -LinkedNodeModules does not cover that.
function Get-ExternalFrontendModulesLink {
    param([Parameter(Mandatory)] [string]$RepoRoot)
    $frontend = [IO.Path]::Combine($RepoRoot, 'frontend')
    $modules = [IO.Path]::Combine($frontend, 'node_modules')
    $root = Get-BuildFinalPath -Path $RepoRoot
    if (-not $root.Path) {
        return New-BuildModulesRefusal -Link $RepoRoot -Frontend $true -RealTarget 'unresolved' -Checkout $RepoRoot -Reason "the OS cannot open the checkout root: $($root.Error)"
    }
    $realRoot = $root.Path
    # A missing frontend is left to npm to report, as before.
    if (-not [GormlinBuildFinalPath]::EntryExists($frontend)) { return $null }
    $front = Get-BuildFinalPath -Path $frontend
    if (-not $front.Path) {
        return New-BuildModulesRefusal -Link $frontend -Frontend $true -RealTarget 'unresolved' -Checkout $realRoot -Reason "the OS cannot open frontend: $($front.Error)"
    }
    if (-not (Test-BuildPathWithin -Root $realRoot -Path $front.Path)) {
        return New-BuildModulesRefusal -Link $frontend -Frontend $true -RealTarget $front.Path -Checkout $realRoot -Reason 'frontend itself is outside this checkout'
    }
    if (-not [GormlinBuildFinalPath]::EntryExists($modules)) { return $null }
    $mods = Get-BuildFinalPath -Path $modules
    if (-not $mods.Path) {
        return New-BuildModulesRefusal -Link $modules -Frontend $false -RealTarget 'unresolved' -Checkout $realRoot -Reason "the OS cannot open node_modules: $($mods.Error)"
    }
    if (Test-BuildPathWithin -Root $realRoot -Path $mods.Path) { return $null }
    return New-BuildModulesRefusal -Link $modules -Frontend $false -RealTarget $mods.Path -Checkout $realRoot -Reason 'real target is outside this checkout'
}
