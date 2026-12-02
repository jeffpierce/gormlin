# Helper for tools/build.ps1: finds a frontend\node_modules that a junction or
# symbolic link places outside this checkout. npm ci deletes the contents of
# node_modules and follows such a link into its target, so it would delete
# another checkout's modules (gormlin_bugs:576). Each link's target is read
# from the link itself (Get-Item .Target works in Windows PowerShell 5.1 and
# PowerShell 7); the path is never resolved by a call that may return the
# junction's own path (gormlin_bugs:572). Anything the guard cannot resolve is
# refused (fail closed), never judged inside.

# Get-BuildVolumeMount maps 'Volume{GUID}' to where that volume is mounted
# (C:\, or a mount folder), or $null when it has none or cannot be read.
function Get-BuildVolumeMount {
    param([Parameter(Mandatory)] [string]$Guid)
    $device = '\\?\' + $Guid + '\'
    try {
        foreach ($v in @(Get-CimInstance -ClassName Win32_Volume -Property DeviceID, Name -ErrorAction Stop)) {
            if ("$($v.DeviceID)".Equals($device, [StringComparison]::OrdinalIgnoreCase) -and
                "$($v.Name)" -match '^[A-Za-z]:\\') {
                return "$($v.Name)"
            }
        }
    }
    catch { }
    return $null
}

function New-BuildUnresolvedLink {
    param($Item, [string]$Target, [string]$Why)
    return [pscustomobject]@{ UnresolvedLink = $Item.FullName; Target = $Target; Reason = "cannot resolve link target ($Why)" }
}

# Get-BuildLinkTarget returns $null for a path that is not a link, a rooted
# Win32 path (C:\x or \\server\share\x), or a plain relative path the caller
# resolves against the link's folder. NT namespace forms are mapped: the \??\,
# \\?\ and \\.\ prefixes are dropped (PowerShell 7 drops \??\ itself, so
# Volume{GUID}\x arrives unrooted), UNC\server\share becomes \\server\share and
# Volume{GUID}\x becomes its mount point. Any other form throws a record the
# caller turns into a refusal.
function Get-BuildLinkTarget {
    param([Parameter(Mandatory)] $Item)
    if (($Item.Attributes -band [IO.FileAttributes]::ReparsePoint) -eq 0) { return $null }
    # 5.1 returns string[], 7 a string. A reparse point with no readable target
    # (a cloud placeholder, say) is not a link here.
    $raw = @($Item.Target) | Where-Object { -not [string]::IsNullOrWhiteSpace($_) } | Select-Object -First 1
    if (-not $raw) { return $null }
    $target = $raw.Replace('/', '\')
    $prefixed = $false
    foreach ($prefix in @('\??\', '\\?\', '\\.\')) {
        if ($target.StartsWith($prefix)) { $target = $target.Substring(4); $prefixed = $true; break }
    }
    if ($target -match '^UNC\\[^\\]') { return '\\' + $target.Substring(4) }
    if ($target -match '^(Volume\{[0-9A-Fa-f-]+\})(\\.*)?$') {
        $mount = Get-BuildVolumeMount -Guid $Matches[1]
        if (-not $mount) { throw (New-BuildUnresolvedLink -Item $Item -Target $raw -Why "volume $($Matches[1]) has no drive or folder mount") }
        return [IO.Path]::Combine($mount, "$($Matches[2])".TrimStart('\'))
    }
    if ($target -match '^[A-Za-z]:\\' -or $target -match '^\\\\[^\\?.]') { return $target }
    if ($prefixed -or $target -match '^(GLOBALROOT|GLOBAL\?\?|Device|\?\?|Volume\{)' -or
        $target -match '^[A-Za-z]:' -or $target.StartsWith('\')) {
        throw (New-BuildUnresolvedLink -Item $Item -Target $raw -Why 'NT namespace, drive-relative or root-relative path with no drive path mapping')
    }
    return $target
}

# Resolve-BuildRealPath follows every junction and symbolic link from the drive
# root down, so the result names no link. A missing component ends the walk and
# the rest of the path is kept as written.
function Resolve-BuildRealPath {
    param([Parameter(Mandatory)] [string]$Path)
    $pending = [IO.Path]::GetFullPath($Path)
    for ($hops = 0; $hops -le 40; $hops++) {
        $root = [IO.Path]::GetPathRoot($pending)
        $parts = @($pending.Substring($root.Length).Split([char[]]@('\', '/'), [StringSplitOptions]::RemoveEmptyEntries))
        $current = $root
        $relinked = $false
        for ($k = 0; $k -lt $parts.Count; $k++) {
            $next = [IO.Path]::Combine($current, $parts[$k])
            $item = Get-Item -LiteralPath $next -Force -ErrorAction SilentlyContinue
            if (-not $item) {
                return [IO.Path]::Combine([string[]](@($current) + $parts[$k..($parts.Count - 1)]))
            }
            $target = Get-BuildLinkTarget -Item $item
            if ($target) {
                if (-not [IO.Path]::IsPathRooted($target)) { $target = [IO.Path]::Combine($current, $target) }
                $rest = if ($k + 1 -lt $parts.Count) { @($parts[($k + 1)..($parts.Count - 1)]) } else { @() }
                $pending = [IO.Path]::GetFullPath([IO.Path]::Combine([string[]](@($target) + $rest)))
                $relinked = $true
                break
            }
            $current = $next
        }
        if (-not $relinked) { return $current }
    }
    throw "link chain longer than 40 hops: $Path"
}

function Test-BuildPathWithin {
    param([string]$Root, [string]$Path)
    $r = $Root.TrimEnd('\', '/')
    $p = $Path.TrimEnd('\', '/')
    return $p.Equals($r, [StringComparison]::OrdinalIgnoreCase) -or
        $p.StartsWith($r + '\', [StringComparison]::OrdinalIgnoreCase)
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
    $phase = 'frontend'
    try {
        $realRoot = Resolve-BuildRealPath -Path $RepoRoot
        $realFrontend = Resolve-BuildRealPath -Path $frontend
        if (-not (Test-BuildPathWithin -Root $realRoot -Path $realFrontend)) {
            $item = Get-Item -LiteralPath $frontend -Force -ErrorAction SilentlyContinue
            $target = if ($item) { Get-BuildLinkTarget -Item $item } else { $null }
            $type = if ($target) { "$($item.LinkType)" } else { 'link chain' }
            if (-not $target) { $target = $realFrontend }
            return [pscustomobject]@{ Link = $frontend; LinkType = $type; Target = $target; RealTarget = $realFrontend; Frontend = $true; Reason = 'frontend itself is outside this checkout'; Checkout = $realRoot }
        }
        $phase = 'node_modules'
        $item = Get-Item -LiteralPath $modules -Force -ErrorAction SilentlyContinue
        if (-not $item) { return $null }
        $realModules = Resolve-BuildRealPath -Path $modules
        if (Test-BuildPathWithin -Root $realRoot -Path $realModules) { return $null }
        $target = Get-BuildLinkTarget -Item $item
        # No link on node_modules itself, yet it resolves outside: a link deeper
        # in the chain moved it. Name node_modules itself.
        $type = if ($target) { "$($item.LinkType)" } else { 'link chain' }
        if (-not $target) { $target = $realModules }
        return [pscustomobject]@{ Link = $modules; LinkType = $type; Target = $target; RealTarget = $realModules; Frontend = $false; Reason = 'real target is outside this checkout'; Checkout = $realRoot }
    }
    catch {
        $u = $_.TargetObject
        $isFrontend = $phase -eq 'frontend'
        if ($u -and $u.PSObject.Properties['UnresolvedLink']) {
            return [pscustomobject]@{ Link = $u.UnresolvedLink; LinkType = 'unresolvable link'; Target = $u.Target; RealTarget = 'unresolved'; Frontend = $isFrontend; Reason = $u.Reason; Checkout = $RepoRoot }
        }
        return [pscustomobject]@{ Link = $(if ($isFrontend) { $frontend } else { $modules }); LinkType = 'unknown'; Target = 'unknown'; RealTarget = 'unresolved'; Frontend = $isFrontend; Reason = "the guard could not resolve the path: $($_.Exception.Message)"; Checkout = $RepoRoot }
    }
}
