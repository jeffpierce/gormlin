#Requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$RuntimeRoot,
    [string]$Version,
    [string]$BuildVersion,
    [string]$ArtifactUrl,
    [string]$Sha256,
    [switch]$Rollback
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

if (-not [IO.Path]::IsPathRooted($RuntimeRoot)) { throw 'RuntimeRoot must be an explicit absolute path.' }
$script:Root = [IO.Path]::GetFullPath($RuntimeRoot)
New-Item -ItemType Directory -Path $script:Root -Force | Out-Null
New-Item -ItemType Directory -Path (Join-Path $script:Root 'versions') -Force | Out-Null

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
if ($uri.Scheme -ne 'https') { throw 'Artifacts must use HTTPS.' }

$old = Read-Json $currentPath
$stage = Join-Path $script:Root ('.stage-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $stage | Out-Null
try {
    $archive = Join-Path $stage 'artifact.zip'
    Invoke-WebRequest -Uri $uri -OutFile $archive -UseBasicParsing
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
    $exe = Join-Path $payload 'gormlin.exe'
    if (-not (Test-Path -LiteralPath $exe -PathType Leaf)) { throw 'Artifact is missing gormlin.exe.' }
    foreach ($required in @('cef/libcef.dll','cef/chrome_elf.dll','cef/icudtl.dat')) {
        if (-not (Test-Path -LiteralPath (Join-Path $payload ($required -replace '/', '\')) -PathType Leaf)) { throw "Artifact is missing required CEF runtime file: $required" }
    }
    # gormlin.exe is a windowed program: PowerShell waits for it and captures
    # its output only when the output feeds a pipeline, so it is piped here.
    $reported = ((& $exe '--version' | Write-Output) -join ' ').Trim()
    if ($LASTEXITCODE -ne 0 -or $reported -notmatch ('\b' + [Regex]::Escape($BuildVersion) + '\s*$')) { throw "Executable version mismatch: expected=$BuildVersion actual=$reported" }
    $final = Resolve-VersionPath $Version
    if (Test-Path -LiteralPath $final) { throw "Version directory already exists: $final" }
    Move-Item -LiteralPath $payload -Destination $final
    if ($old) { Set-Pointer (Join-Path $script:Root 'previous.json') $old }
    Set-Pointer $currentPath ([ordered]@{ schema = 1; version = $Version; buildVersion = $BuildVersion })
    Write-Output "installed=$Version build=$BuildVersion root=$script:Root"
} finally {
    if (Test-Path -LiteralPath $stage -PathType Container) { Remove-Item -LiteralPath $stage -Recurse -Force }
}
