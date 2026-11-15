# Shared by the Windows stage helper. All mutation remains under its root lock.
function Assert-PlainPath([string]$Path) {
    $itemPath = [IO.Path]::GetFullPath($Path)
    while ($itemPath) {
        if (Test-Path -LiteralPath $itemPath) {
            $item = Get-Item -LiteralPath $itemPath -Force
            if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Reparse path is not a runtime location: $itemPath" }
        }
        $parent = [IO.Directory]::GetParent($itemPath)
        if (-not $parent) { break }
        $itemPath = $parent.FullName
    }
}

function Resolve-RuntimeRoot([string]$Path) {
    if ($Path -notmatch '^(?:[A-Za-z]:[\\/]|\\\\[^\\]+\\[^\\]+\\)' -or $Path.StartsWith('\\?\')) {
        throw 'RuntimeRoot must be an explicit drive or UNC directory path.'
    }
    $full = [IO.Path]::GetFullPath($Path).TrimEnd('\', '/')
    if ($full -eq [IO.Path]::GetPathRoot($full).TrimEnd('\', '/')) { throw 'A volume/share root cannot be a runtime root.' }
    Assert-PlainPath $full
    return $full
}

function Assert-Contained([string]$Path, [string]$Parent) {
    $full = [IO.Path]::GetFullPath($Path)
    if (-not $full.StartsWith(($Parent.TrimEnd('\', '/') + '\'), [StringComparison]::OrdinalIgnoreCase)) {
        throw 'Runtime path escaped its owning directory.'
    }
    Assert-PlainPath $full
    return $full
}

function Resolve-VersionPath([string]$Name) {
    if ($Name -notmatch '^[0-9A-Za-z][0-9A-Za-z.+_-]{0,127}$' -or $Name.EndsWith('.') -or
        $Name -match '^(?i:CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:\.|$)') { throw 'Invalid release version in pointer.' }
    return Assert-Contained (Join-Path (Join-Path $script:Root 'versions') $Name) $script:Root
}

function Open-RuntimeLock {
    [IO.Directory]::CreateDirectory($script:Root) | Out-Null
    $path = Join-Path $script:Root '.runtime-update.lock'
    Assert-PlainPath $path
    try { return [IO.File]::Open($path, [IO.FileMode]::OpenOrCreate, [IO.FileAccess]::ReadWrite, [IO.FileShare]::None) }
    catch { throw "Cannot acquire runtime update lock; another operation or filesystem error prevents this update: $($_.Exception.Message)" }
}

function Read-RuntimeJson([string]$Path) {
    Assert-PlainPath $Path
    if (-not (Test-Path -LiteralPath $Path)) { return $null }
    $item = Get-Item -LiteralPath $Path -Force
    if ($item.PSIsContainer -or $item.Length -gt 65536) { throw "Invalid runtime pointer file: $Path" }
    try {
        $value = [IO.File]::ReadAllText($Path) | ConvertFrom-Json
        if ($value -isnot [pscustomobject]) { throw 'Pointer must be a JSON object.' }
        return $value
    } catch { throw "Unreadable runtime pointer; preserving it: $Path" }
}

function Write-RuntimeJson([string]$Path, $Value) {
    Assert-PlainPath $Path
    if ((Test-Path -LiteralPath $Path) -and -not (Test-Path -LiteralPath $Path -PathType Leaf)) { throw "Pointer is not a regular file: $Path" }
    $tmp = "$Path.$([Guid]::NewGuid().ToString('N')).tmp"
    try {
        $bytes = [Text.UTF8Encoding]::new($false).GetBytes(($Value | ConvertTo-Json -Depth 8))
        $stream = [IO.FileStream]::new($tmp, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None)
        try { $stream.Write($bytes, 0, $bytes.Length); $stream.Flush($true) } finally { $stream.Dispose() }
        if ([IO.File]::Exists($Path)) { [IO.File]::Replace($tmp, $Path, $null) }
        else { [IO.File]::Move($tmp, $Path) }
    } finally {
        if ([IO.File]::Exists($tmp)) { Assert-PlainPath $tmp; [IO.File]::Delete($tmp) }
    }
}

function Remove-OwnedStage([string]$Stage) {
    $checked = Assert-Contained $Stage $script:Root
    if ([IO.Path]::GetFileName($checked) -notmatch '^\.stage-[a-f0-9]{32}$') { throw 'Refusing cleanup of an unowned staging path.' }
    if (Test-Path -LiteralPath $checked) {
        # Walk without following links before permitting recursive removal.
        Get-RuntimeInventory $checked | Out-Null
        Remove-Item -LiteralPath $checked -Recurse -Force
    }
}
