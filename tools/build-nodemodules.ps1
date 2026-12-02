# Helper for tools/build.ps1: finds a frontend\node_modules that a junction or
# symbolic link places outside this checkout. npm ci deletes the contents of
# node_modules and follows such a link into its target, so it would delete
# another checkout's modules (gormlin_bugs:576). Each link's target is read
# from the link itself (Get-Item .Target works in Windows PowerShell 5.1 and
# PowerShell 7); the path is never resolved by a call that may return the
# junction's own path (gormlin_bugs:572).

function Get-BuildLinkTarget {
    param([Parameter(Mandatory)] $Item)
    if (($Item.Attributes -band [IO.FileAttributes]::ReparsePoint) -eq 0) { return $null }
    # 5.1 returns string[], 7 a string. A reparse point with no readable target
    # (a cloud placeholder, say) is not a link here.
    $target = @($Item.Target) | Where-Object { -not [string]::IsNullOrWhiteSpace($_) } | Select-Object -First 1
    if (-not $target) { return $null }
    if ($target.StartsWith('\\?\UNC\')) { return '\\' + $target.Substring(8) }
    if ($target.StartsWith('\??\') -or $target.StartsWith('\\?\')) { return $target.Substring(4) }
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
# has: node_modules is a real directory, is missing, or is linked to a place
# inside this checkout. Otherwise it returns the first link on the path
# (frontend, then frontend\node_modules) whose real target is outside.
function Get-ExternalFrontendModulesLink {
    param([Parameter(Mandatory)] [string]$RepoRoot)
    $modules = [IO.Path]::Combine($RepoRoot, 'frontend', 'node_modules')
    if (-not (Get-Item -LiteralPath $modules -Force -ErrorAction SilentlyContinue)) { return $null }
    $realRoot = Resolve-BuildRealPath -Path $RepoRoot
    $realModules = Resolve-BuildRealPath -Path $modules
    if (Test-BuildPathWithin -Root $realRoot -Path $realModules) { return $null }
    foreach ($level in @([IO.Path]::Combine($RepoRoot, 'frontend'), $modules)) {
        $item = Get-Item -LiteralPath $level -Force
        $target = Get-BuildLinkTarget -Item $item
        if ($target) {
            $real = Resolve-BuildRealPath -Path $level
            if (-not (Test-BuildPathWithin -Root $realRoot -Path $real)) {
                return [pscustomobject]@{ Link = $level; LinkType = "$($item.LinkType)"; Target = $target; RealTarget = $real; Modules = $realModules; Checkout = $realRoot }
            }
        }
    }
    # No link at either level, yet node_modules resolves outside: a link deeper
    # in the chain moved it. Name node_modules itself.
    return [pscustomobject]@{ Link = $modules; LinkType = 'link chain'; Target = $realModules; RealTarget = $realModules; Modules = $realModules; Checkout = $realRoot }
}
