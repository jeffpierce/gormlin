[CmdletBinding()]
param(
    [string] $RepoRoot = (Split-Path -Parent $PSScriptRoot),
    [string] $OutputPath
)

$ErrorActionPreference = 'Stop'
$resolvedRoot = (Resolve-Path -LiteralPath $RepoRoot).Path
if (-not (Test-Path -LiteralPath (Join-Path $resolvedRoot 'tools/build-macos.sh'))) {
    throw "Not a Gormlin source root: $resolvedRoot"
}

$git = Get-Command git -ErrorAction SilentlyContinue
if (-not $git) { throw 'git is required to record the source identity.' }
function Invoke-CheckedGit([string[]] $Arguments, [string] $Purpose) {
    $output = @(& $git.Source -C $resolvedRoot @Arguments 2>&1)
    if ($LASTEXITCODE -ne 0) { throw "git $($Arguments -join ' ') failed while $Purpose (exit $LASTEXITCODE): $($output -join ' ')" }
    return $output
}
# git prints nothing on a detached HEAD, so the first line may be $null; the 'detached' fallback below handles it.
$branch = ((Invoke-CheckedGit @('branch', '--show-current') 'reading the source branch' | Select-Object -First 1) -as [string]).Trim()
$commit = (Invoke-CheckedGit @('rev-parse', 'HEAD') 'reading the source commit' | Select-Object -First 1).Trim()
if ($commit -notmatch '^[0-9a-fA-F]{40,64}$') { throw 'Could not read the source commit from this checkout.' }
$status = @(Invoke-CheckedGit @('status', '--porcelain', '--untracked-files=all') 'reading the dirty source state')
$sourceDirty = $status.Count -gt 0
# The Mac build has no git: the version every build reports (tools/buildversion, the one place it is computed) travels in the manifest.
$go = Get-Command go -ErrorAction SilentlyContinue
if (-not $go) { throw 'go is required to compute the build version (tools/buildversion).' }
Push-Location -LiteralPath $resolvedRoot
try { $versionOutput = @(& $go.Source run ./tools/buildversion 2>&1); $versionExit = $LASTEXITCODE } finally { Pop-Location }
if ($versionExit -ne 0) { throw "tools/buildversion failed (exit $versionExit): $($versionOutput -join ' ')" }
$sourceVersion = ($versionOutput | Select-Object -First 1).ToString().Trim()
if ($sourceVersion -notmatch '^[0-9]+\.[0-9]+\.[0-9]+\+[0-9a-f]+(\.dirty)?$') { throw "tools/buildversion produced an unusable version: $sourceVersion" }
$shortCommit = $commit.Substring(0, 12).ToLowerInvariant()
if ([string]::IsNullOrWhiteSpace($branch)) { $branch = 'detached' }
$safeBranch = [regex]::Replace($branch, '[^A-Za-z0-9._-]+', '-')
if ([string]::IsNullOrWhiteSpace($OutputPath)) {
    $OutputPath = Join-Path $resolvedRoot ("dist/Gormlin-Mac-Source-{0}-{1}-{2}.zip" -f $safeBranch, $shortCommit, [DateTime]::UtcNow.ToString('yyyyMMddTHHmmssZ'))
}
$resolvedOutput = [System.IO.Path]::GetFullPath($OutputPath)
if ($resolvedOutput.StartsWith($resolvedRoot + [System.IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase) -and
    $resolvedOutput.Substring($resolvedRoot.Length + 1).Split([System.IO.Path]::DirectorySeparatorChar)[0] -ne 'dist') {
    throw 'OutputPath must be outside the source tree or inside its dist directory.'
}

$excludedDirectories = @('.git', '.tmp', '.reviewtmp', '.local-history', '.codex', '.gormlin', 'profiles', 'node_modules', 'third_party', 'dist')
$excludedSensitiveDirectories = @('credentials', 'secrets', 'private-keys')
$excludedFileNames = @('.env', '.credentials', '.credentials.json', 'credentials.json', 'id_rsa', 'id_ed25519')
$excludedExtensions = @('.exe', '.dll', '.dylib', '.so', '.sqlite', '.sqlite3', '.db')
$excludedRelativeDirectories = @('internal/assets/dist')
# .gitignore is the one definition of local-only material (working history,
# design notes, agent worktrees, build residue). Skip whatever git reports as
# ignored, in addition to the fixed safety exclusions above.
$gitIgnoredPaths = [System.Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
foreach ($ignored in @(Invoke-CheckedGit @('-c', 'core.quotePath=false', 'ls-files', '--others', '--ignored', '--exclude-standard', '--directory') 'reading git-ignored paths')) {
    $trimmed = "$ignored".Trim().TrimEnd('/')
    if ($trimmed) { [void]$gitIgnoredPaths.Add($trimmed) }
}

function Test-ExcludedPath([string] $RelativePath, [string] $Name, [bool] $IsDirectory) {
    if ($gitIgnoredPaths.Contains($RelativePath.Replace([string][char]92, '/'))) { return $true }
    $segments = $RelativePath.Split('/')
    if ($IsDirectory -and ($excludedDirectories -contains $Name -or $excludedSensitiveDirectories -contains $Name.ToLowerInvariant())) { return $true }
    if ($IsDirectory -and $excludedRelativeDirectories -contains $RelativePath.Replace([string][char]92, '/')) { return $true }
    if (-not $IsDirectory) {
        if ($excludedFileNames -contains $Name.ToLowerInvariant()) { return $true }
        if (@($segments | Where-Object { $excludedSensitiveDirectories -contains $_.ToLowerInvariant() }).Count -gt 0) { return $true }
        if ($excludedExtensions -contains [System.IO.Path]::GetExtension($Name).ToLowerInvariant()) { return $true }
        if ($Name -like '.env.*' -or $Name -like '*.credentials.*' -or $Name -like 'secrets.*') { return $true }
    }
    return $false
}

$sourceFiles = [System.Collections.Generic.List[object]]::new()
$pendingDirectories = [System.Collections.Generic.Stack[string]]::new()
$pendingDirectories.Push($resolvedRoot)
while ($pendingDirectories.Count -gt 0) {
    $directory = $pendingDirectories.Pop()
    foreach ($entry in [System.IO.Directory]::EnumerateFileSystemEntries($directory)) {
        $item = Get-Item -LiteralPath $entry -Force
        $relative = [System.IO.Path]::GetRelativePath($resolvedRoot, $item.FullName).Replace([string][char]92, '/')
        if (($item.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0) { continue }
        if ($item.PSIsContainer) {
            if (-not (Test-ExcludedPath $relative $item.Name $true)) { $pendingDirectories.Push($item.FullName) }
            continue
        }
        if (Test-ExcludedPath $relative $item.Name $false) { continue }
        $sourceFiles.Add([pscustomobject]@{ FullName = $item.FullName; RelativePath = $relative })
    }
}
$sourceFiles = @($sourceFiles | Sort-Object -Property RelativePath)
if ($sourceFiles.Count -eq 0) { throw 'No source files were selected.' }
$selectedPaths = [System.Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
foreach ($sourceFile in $sourceFiles) { [void]$selectedPaths.Add($sourceFile.RelativePath) }
foreach ($requiredPath in @('go.mod', 'go.sum', 'frontend/package.json', 'frontend/package-lock.json', 'tools/build-macos.sh', 'tools/build-source-identity.sh', 'tools/fetch-cef-macos.sh', 'tools/cef/pin.json', 'tools/cef/pin.mjs', 'tools/macos/Gormlin-Info.plist', 'tools/macos/Gormlin-Helper-Info.plist', 'tools/icons/gormlin-1024.png')) {
    if (-not $selectedPaths.Contains($requiredPath)) { throw "Required Mac build source is missing from the bundle selection: $requiredPath" }
}
$appInfo = [xml][System.IO.File]::ReadAllText((Join-Path $resolvedRoot 'tools/macos/Gormlin-Info.plist'))
$cefPin = Get-Content -LiteralPath (Join-Path $resolvedRoot 'tools/cef/pin.json') -Raw | ConvertFrom-Json
$macPin = $cefPin.platforms.'macos-arm64'
$minimumNode = $appInfo.SelectSingleNode("//key[normalize-space(.)='LSMinimumSystemVersion']/following-sibling::*[1]")
$minimumMacOS = if ($minimumNode) { $minimumNode.InnerText.Trim() } else { '' }
if ($minimumMacOS -ne $macPin.minimumOS) { throw "App minimum macOS '$minimumMacOS' differs from pinned CEF minimum '$($macPin.minimumOS)'." }

$instructions = @(
    'MAC BUILD INSTRUCTIONS',
    "1. Extract this archive on an Apple Silicon Mac running macOS $minimumMacOS or newer.",
    '2. Open Terminal and change into the extracted Gormlin-Mac-Source directory.',
    '3. Run: sh tools/build-macos.sh',
    '4. Launch the resulting app with: open dist/Gormlin.app',
    "The build script fetches CEF $($cefPin.cefVersion) / Chromium $($cefPin.chromiumVersion), validates SHA-1 and SHA-256 against tools/cef/pin.json, checks API $($cefPin.apiVersion) and package notices, and refuses to replace a mismatched SDK.",
    'The build script builds the frontend and Go application locally for darwin/arm64; this bundle is source, not a native Mac build.'
)
if (Test-Path -LiteralPath $resolvedOutput) { throw "Output already exists: $resolvedOutput" }
[void][System.IO.Directory]::CreateDirectory((Split-Path -Parent $resolvedOutput))
$temporaryOutput = "$resolvedOutput.partial"
if (Test-Path -LiteralPath $temporaryOutput) { throw "Temporary output already exists: $temporaryOutput" }
Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem
$archive = [System.IO.Compression.ZipFile]::Open($temporaryOutput, [System.IO.Compression.ZipArchiveMode]::Create)
try {
    foreach ($sourceFile in $sourceFiles) {
        try {
            $zipEntry = [System.IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive, $sourceFile.FullName, "Gormlin-Mac-Source/$($sourceFile.RelativePath)", [System.IO.Compression.CompressionLevel]::Optimal)
            # Windows has no exec bit; record unix mode so ./tools/*.sh runs after extraction on the Mac.
            $unixMode = if ($sourceFile.RelativePath -like '*.sh') { 0x81ED } else { 0x81A4 } # 0100755 / 0100644
            $zipEntry.ExternalAttributes = $unixMode -shl 16
        }
        catch {
            throw "Could not read source file '$($sourceFile.RelativePath)' into the archive; it may have changed or disappeared: $($_.Exception.Message)"
        }
    }
    $manifest = @(
        'schema=Gormlin-Mac-Source-Manifest-v1',
        "source_branch=$branch",
        "source_commit=$commit",
        "source_dirty=$($sourceDirty.ToString().ToLowerInvariant())",
        "source_version=$sourceVersion",
        '',
        ($instructions -join "`n")
    ) -join "`n"
    $manifestEntry = $archive.CreateEntry('Gormlin-Mac-Source/MAC-SOURCE-MANIFEST.txt', [System.IO.Compression.CompressionLevel]::Optimal)
    $manifestEntry.ExternalAttributes = 0x81A4 -shl 16
    $writer = [System.IO.StreamWriter]::new($manifestEntry.Open(), [System.Text.UTF8Encoding]::new($false))
    try { $writer.Write($manifest) } finally { $writer.Dispose() }
}
catch {
    $archive.Dispose()
    Remove-Item -LiteralPath $temporaryOutput -Force -ErrorAction SilentlyContinue
    throw
}
$archive.Dispose()
# .NET on Windows stamps entries as made-by FAT (0), and unzip/Archive Utility ignore the mode bits unless made-by is Unix (3). Patch each central-directory header.
$zipBytes = [System.IO.File]::ReadAllBytes($temporaryOutput)
for ($p = $zipBytes.Length - 22; $p -ge 0; $p--) { if ($zipBytes[$p] -eq 0x50 -and $zipBytes[$p+1] -eq 0x4b -and $zipBytes[$p+2] -eq 5 -and $zipBytes[$p+3] -eq 6) { break } }
if ($p -lt 0) { Remove-Item -LiteralPath $temporaryOutput -Force; throw 'Zip end-of-central-directory record not found; cannot set unix modes.' }
$entryCount = [BitConverter]::ToUInt16($zipBytes, $p + 10)
$cursor = [int][BitConverter]::ToUInt32($zipBytes, $p + 16)
for ($n = 0; $n -lt $entryCount; $n++) {
    if ([BitConverter]::ToUInt32($zipBytes, $cursor) -ne 0x02014b50) { Remove-Item -LiteralPath $temporaryOutput -Force; throw "Unexpected central directory record at entry $n." }
    $zipBytes[$cursor + 5] = 3
    $cursor += 46 + [BitConverter]::ToUInt16($zipBytes, $cursor + 28) + [BitConverter]::ToUInt16($zipBytes, $cursor + 30) + [BitConverter]::ToUInt16($zipBytes, $cursor + 32)
}
[System.IO.File]::WriteAllBytes($temporaryOutput, $zipBytes)
Move-Item -LiteralPath $temporaryOutput -Destination $resolvedOutput

Write-Output "Created $resolvedOutput"
Write-Output "Included $($sourceFiles.Count) source files; manifest: Gormlin-Mac-Source/MAC-SOURCE-MANIFEST.txt"
Write-Output "source_version=$sourceVersion"
Write-Output "source_commit=$commit source_dirty=$($sourceDirty.ToString().ToLowerInvariant())"
