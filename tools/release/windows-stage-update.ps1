#Requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$RuntimeRoot,
    [string]$Version,
    [string]$BuildVersion,
    [string]$ArtifactUrl,
    [string]$Sha256,
    [string]$FixtureRoot,
    [switch]$Rollback,
    [switch]$Relaunch
)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.IO.Compression.FileSystem

function Write-AtomicJson([string]$Path, $Value) {
    $tmp = "$Path.$([Guid]::NewGuid().ToString('N')).tmp"
    $backup = "$Path.$([Guid]::NewGuid().ToString('N')).bak"
    try {
        [IO.File]::WriteAllText($tmp, ($Value | ConvertTo-Json -Depth 8), [Text.UTF8Encoding]::new($false))
        if (Test-Path -LiteralPath $Path -PathType Leaf) { [IO.File]::Replace($tmp, $Path, $backup) }
        else { [IO.File]::Move($tmp, $Path) }
    } finally {
        if (Test-Path -LiteralPath $tmp -PathType Leaf) { Remove-Item -LiteralPath $tmp -Force }
        if (Test-Path -LiteralPath $backup -PathType Leaf) { Remove-Item -LiteralPath $backup -Force }
    }
}

function Read-Json([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) { return $null }
    return (Get-Content -LiteralPath $Path -Raw | ConvertFrom-Json)
}

function Resolve-VersionPath([string]$Name) {
    if ($Name -notmatch '^[0-9A-Za-z][0-9A-Za-z.+_-]{0,127}$') { throw "Invalid release version in pointer: $Name" }
    return Join-Path (Join-Path $script:Root 'versions') $Name
}

function Set-Pointer([string]$Path, $Pointer) {
    Write-AtomicJson $Path $Pointer
}

function Recover-InterruptedSwap {
    $txnPath = Join-Path $script:Root 'pending-swap.json'
    $txn = Read-Json $txnPath
    if (-not $txn) { return }
    $currentPath = Join-Path $script:Root 'current.json'
    $current = Read-Json $currentPath
    if ($current.version -eq $txn.newVersion) {
        Write-Output "recovery=completed version=$($txn.newVersion)"
    }
    elseif ($current.version -eq $txn.oldVersion -or -not $current) {
        Write-Output "recovery=kept-current version=$($txn.oldVersion)"
    }
    else {
        $oldPath = Resolve-VersionPath $txn.oldVersion
        if (-not (Test-Path -LiteralPath (Join-Path $oldPath 'gormlin.exe') -PathType Leaf)) {
            throw "Interrupted update has an unexpected pointer and old runtime is unavailable: $($txn.oldVersion)"
        }
        Set-Pointer $currentPath ([ordered]@{ schema = 1; version = $txn.oldVersion; recoveredUtc = [DateTime]::UtcNow.ToString('o') })
        Write-Output "recovery=restored version=$($txn.oldVersion)"
    }
    Remove-Item -LiteralPath $txnPath -Force
}

if ($FixtureRoot) {
    $script:Root = [IO.Path]::GetFullPath($FixtureRoot)
    if (-not [IO.Path]::IsPathRooted($FixtureRoot)) { throw 'FixtureRoot must be an absolute path.' }
} else {
    if (-not [IO.Path]::IsPathRooted($RuntimeRoot)) { throw 'RuntimeRoot must be an explicit absolute path.' }
    $script:Root = [IO.Path]::GetFullPath($RuntimeRoot)
    if ($env:LOCALAPPDATA) {
        $profileRoot = [IO.Path]::GetFullPath((Join-Path $env:LOCALAPPDATA 'Gormlin')).TrimEnd('\')
        $candidate = $script:Root.TrimEnd('\')
        if ($candidate.Equals($profileRoot, [StringComparison]::OrdinalIgnoreCase) -or
            $candidate.StartsWith(($profileRoot + '\'), [StringComparison]::OrdinalIgnoreCase)) {
            throw 'RuntimeRoot cannot be inside the Gormlin profile directory.'
        }
    }
}
$rootWithoutSlash = $script:Root.TrimEnd('\')
$driveWithoutSlash = [IO.Path]::GetPathRoot($script:Root).TrimEnd('\')
if ($rootWithoutSlash -eq $driveWithoutSlash) { throw 'Runtime root cannot be a drive root.' }
New-Item -ItemType Directory -Path $script:Root -Force | Out-Null
New-Item -ItemType Directory -Path (Join-Path $script:Root 'versions') -Force | Out-Null
$ownerPath = Join-Path $script:Root 'runtime-owner.json'
$owner = Read-Json $ownerPath
if ($owner -and $owner.application -ne 'gormlin') { throw "Runtime root is owned by another application: $script:Root" }
if (-not $owner) { Write-AtomicJson $ownerPath ([ordered]@{ schema = 1; application = 'gormlin'; createdUtc = [DateTime]::UtcNow.ToString('o') }) }
Recover-InterruptedSwap

$currentPath = Join-Path $script:Root 'current.json'
if ($Rollback) {
    $previous = Read-Json (Join-Path $script:Root 'previous.json')
    if (-not $previous -or -not $previous.version) { throw 'No previous runtime is available for rollback.' }
    $previousPath = Resolve-VersionPath $previous.version
    if (-not (Test-Path -LiteralPath (Join-Path $previousPath 'gormlin.exe') -PathType Leaf)) { throw "Previous runtime is incomplete: $($previous.version)" }
    $current = Read-Json $currentPath
    if ($current) { Set-Pointer (Join-Path $script:Root 'previous.json') $current }
    Set-Pointer $currentPath $previous
    Write-Output "rollback=current:$($previous.version)"
    exit 0
}

if (-not $Version -or -not $BuildVersion -or -not $ArtifactUrl -or $Sha256 -notmatch '^[0-9a-fA-F]{64}$') {
    throw 'Install requires Version, BuildVersion, ArtifactUrl and a 64-digit SHA256.'
}
if ($Version -notmatch '^[0-9A-Za-z][0-9A-Za-z.+_-]{0,127}$') { throw 'Version contains unsupported characters.' }
$uri = [Uri]$ArtifactUrl
if ($FixtureRoot) {
    if ($uri.Scheme -ne 'file') { throw 'FixtureRoot runs accept only a local file: artifact URL.' }
} elseif ($uri.Scheme -ne 'https') { throw 'Production artifacts must use HTTPS.' }

$old = Read-Json $currentPath
$stage = Join-Path $script:Root ('.stage-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $stage | Out-Null
try {
    $archive = Join-Path $stage 'artifact.zip'
    if ($uri.Scheme -eq 'file') { Copy-Item -LiteralPath $uri.LocalPath -Destination $archive }
    else { Invoke-WebRequest -Uri $uri -OutFile $archive -UseBasicParsing }
    $actual = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash
    if ($actual -ine $Sha256) { throw "Artifact SHA256 mismatch: expected=$Sha256 actual=$actual" }
    $zip = [IO.Compression.ZipFile]::OpenRead($archive)
    try {
        foreach ($entry in $zip.Entries) {
            if ($entry.FullName -match '(^/|^[A-Za-z]:|(^|/)\.\.(?:/|$))' -or $entry.FullName.Contains('\')) { throw "Unsafe ZIP entry: $($entry.FullName)" }
            if (($entry.ExternalAttributes -shr 16 -band 0xF000) -eq 0xA000) { throw "ZIP contains a symbolic link: $($entry.FullName)" }
        }
    } finally { $zip.Dispose() }
    $payload = Join-Path $stage 'payload'
    [IO.Compression.ZipFile]::ExtractToDirectory($archive, $payload)
    $manifestPath = Join-Path $payload 'runtime-manifest.json'
    $manifest = Read-Json $manifestPath
    if (-not $manifest -or $manifest.schema -ne 1 -or $manifest.version -ne $Version -or $manifest.buildVersion -ne $BuildVersion -or -not $manifest.cefBuild -or -not $manifest.files) {
        throw 'Runtime manifest identity does not match the requested version/build.'
    }
    $exe = Join-Path $payload 'gormlin.exe'
    if (-not (Test-Path -LiteralPath $exe -PathType Leaf)) { throw 'Artifact is missing gormlin.exe.' }
    foreach ($required in @('cef/libcef.dll','cef/chrome_elf.dll','cef/icudtl.dat')) {
        if (-not (Test-Path -LiteralPath (Join-Path $payload ($required -replace '/', '\')) -PathType Leaf)) { throw "Artifact is missing required CEF runtime file: $required" }
    }
    $reported = ((& $exe '--version') -join ' ').Trim()
    if ($LASTEXITCODE -ne 0 -or $reported -notmatch ('\b' + [Regex]::Escape($BuildVersion) + '\s*$')) { throw "Executable version mismatch: expected=$BuildVersion actual=$reported" }
    foreach ($item in $manifest.files) {
        $filePath = Join-Path $payload ($item.path -replace '/', '\')
        if (-not (Test-Path -LiteralPath $filePath -PathType Leaf)) { throw "Runtime file missing: $($item.path)" }
        if ((Get-FileHash -LiteralPath $filePath -Algorithm SHA256).Hash -ine $item.sha256) { throw "Runtime file hash mismatch: $($item.path)" }
    }
    $final = Resolve-VersionPath $Version
    if (Test-Path -LiteralPath $final) {
        $existing = Read-Json (Join-Path $final 'runtime-manifest.json')
        if (-not $existing -or $existing.buildVersion -ne $BuildVersion -or $existing.cefBuild -ne $manifest.cefBuild) { throw "Version directory already exists with different contents: $final" }
        $expectedFiles = @($manifest.files | Sort-Object path | ForEach-Object { "$($_.path)|$($_.sha256)" }) -join "`n"
        $existingFiles = @($existing.files | Sort-Object path | ForEach-Object { "$($_.path)|$($_.sha256)" }) -join "`n"
        if ($expectedFiles -cne $existingFiles) { throw "Version directory manifest differs from the artifact: $final" }
        foreach ($item in $existing.files) {
            $existingFile = Join-Path $final ($item.path -replace '/', '\')
            if (-not (Test-Path -LiteralPath $existingFile -PathType Leaf) -or (Get-FileHash -LiteralPath $existingFile -Algorithm SHA256).Hash -ine $item.sha256) {
                throw "Existing runtime file failed integrity check: $($item.path)"
            }
        }
    } else { Move-Item -LiteralPath $payload -Destination $final }
    Set-Pointer (Join-Path $script:Root 'pending-swap.json') ([ordered]@{ oldVersion = if ($old) { $old.version } else { '' }; newVersion = $Version })
    if ($old) { Set-Pointer (Join-Path $script:Root 'previous.json') $old }
    Set-Pointer $currentPath ([ordered]@{ schema = 1; version = $Version; buildVersion = $BuildVersion; updatedUtc = [DateTime]::UtcNow.ToString('o') })
    Remove-Item -LiteralPath (Join-Path $script:Root 'pending-swap.json') -Force
    Write-Output "installed=$Version build=$BuildVersion root=$script:Root"
    if ($Relaunch) { Start-Process -FilePath (Join-Path $final 'gormlin.exe') }
} finally {
    if (Test-Path -LiteralPath $stage -PathType Container) { Remove-Item -LiteralPath $stage -Recurse -Force }
}
