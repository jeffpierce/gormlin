[CmdletBinding(SupportsShouldProcess)]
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
$branch = (Invoke-CheckedGit @('branch', '--show-current') 'reading the source branch' | Select-Object -First 1).Trim()
$commit = (Invoke-CheckedGit @('rev-parse', 'HEAD') 'reading the source commit' | Select-Object -First 1).Trim()
if ($commit -notmatch '^[0-9a-fA-F]{40,64}$') { throw 'Could not read the source commit from this checkout.' }
$version = (Invoke-CheckedGit @('describe', '--always', '--dirty') 'reading the source version' | Select-Object -First 1).Trim()
$status = @(Invoke-CheckedGit @('status', '--porcelain', '--untracked-files=all') 'reading the dirty source state')
$sourceDirty = $status.Count -gt 0
$builtAt = [DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ssZ')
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
# .gitignore is the one definition of local-only material (RQ-63 history and
# design packet, agent worktrees, build residue). Skip whatever git reports as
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
if ($WhatIfPreference) {
    Write-Output "Would package $($sourceFiles.Count) source files from $resolvedRoot"
    Write-Output "Would write $resolvedOutput"
    Write-Output "source_commit=$commit source_dirty=$($sourceDirty.ToString().ToLowerInvariant())"
    return
}
if (Test-Path -LiteralPath $resolvedOutput) { throw "Output already exists: $resolvedOutput" }
[void][System.IO.Directory]::CreateDirectory((Split-Path -Parent $resolvedOutput))
$temporaryOutput = "$resolvedOutput.partial"
if (Test-Path -LiteralPath $temporaryOutput) { throw "Temporary output already exists: $temporaryOutput" }
Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem
$archive = [System.IO.Compression.ZipFile]::Open($temporaryOutput, [System.IO.Compression.ZipArchiveMode]::Create)
try {
    $hashLines = [System.Collections.Generic.List[string]]::new()
    foreach ($sourceFile in $sourceFiles) {
        $entryName = "Gormlin-Mac-Source/$($sourceFile.RelativePath)"
        $fileStream = $null
        $entryStream = $null
        $sha = $null
        try {
            # Hash the bytes written to this ZIP entry. FileShare.Read also
            # prevents a Windows writer/deleter from changing this file while
            # its captured payload stream is open.
            $fileStream = [System.IO.File]::Open($sourceFile.FullName, [System.IO.FileMode]::Open, [System.IO.FileAccess]::Read, [System.IO.FileShare]::Read)
            $entry = $archive.CreateEntry($entryName, [System.IO.Compression.CompressionLevel]::Optimal)
            $entryStream = $entry.Open()
            $sha = [System.Security.Cryptography.IncrementalHash]::CreateHash([System.Security.Cryptography.HashAlgorithmName]::SHA256)
            $buffer = [byte[]]::new(65536)
            while (($read = $fileStream.Read($buffer, 0, $buffer.Length)) -gt 0) {
                $entryStream.Write($buffer, 0, $read)
                $sha.AppendData($buffer, 0, $read)
            }
            $hash = [Convert]::ToHexString($sha.GetHashAndReset()).ToLowerInvariant()
            $hashLines.Add("sha256`t$hash`t$($sourceFile.RelativePath)")
        }
        catch {
            throw "Could not read source file '$($sourceFile.RelativePath)' into the archive; it may have changed or disappeared: $($_.Exception.Message)"
        }
        finally {
            if ($entryStream) { $entryStream.Dispose() }
            if ($fileStream) { $fileStream.Dispose() }
            if ($sha) { $sha.Dispose() }
        }
    }
    $afterBranch = (Invoke-CheckedGit @('branch', '--show-current') 'verifying the source branch stayed stable during packaging' | Select-Object -First 1).Trim()
    $afterCommit = (Invoke-CheckedGit @('rev-parse', 'HEAD') 'verifying the source commit stayed stable during packaging' | Select-Object -First 1).Trim()
    # This detects Git identity or porcelain transitions; payload hashes above
    # are the authority for the exact bytes actually placed in the archive.
    $afterStatus = @(Invoke-CheckedGit @('status', '--porcelain', '--untracked-files=all') 'checking Git status after payload capture')
    if ($afterBranch -ne $branch -or $afterCommit -ne $commit) { throw 'The Git branch or commit changed during packaging; no archive will be kept.' }
    if (($afterStatus -join "`n") -ne ($status -join "`n")) { throw 'Git porcelain status changed during payload capture; no archive will be kept.' }
    $manifestHashLines = [string]::Join("`n", $hashLines)
    $manifest = @(
        'schema=Gormlin-Mac-Source-Manifest-v1',
        "source_branch=$branch",
        "source_commit=$commit",
        "source_version=$version",
        "source_dirty=$($sourceDirty.ToString().ToLowerInvariant())",
        "bundle_created_utc=$builtAt",
        "target=macOS $minimumMacOS or newer; Apple Silicon arm64 (darwin/arm64)",
        "source_file_count=$($sourceFiles.Count)",
        'manifest_self_hash=omitted (the manifest contains the payload file hashes)',
        '',
        $instructions,
        '',
        'SOURCE FILE SHA-256',
        $manifestHashLines
    ) -join "`n"
    $manifestEntry = $archive.CreateEntry('Gormlin-Mac-Source/MAC-SOURCE-MANIFEST.txt', [System.IO.Compression.CompressionLevel]::Optimal)
    $writer = [System.IO.StreamWriter]::new($manifestEntry.Open(), [System.Text.UTF8Encoding]::new($false))
    try { $writer.Write($manifest) } finally { $writer.Dispose() }
}
catch {
    $archive.Dispose()
    Remove-Item -LiteralPath $temporaryOutput -Force -ErrorAction SilentlyContinue
    throw
}
$archive.Dispose()
Move-Item -LiteralPath $temporaryOutput -Destination $resolvedOutput

Write-Output "Created $resolvedOutput"
Write-Output "Included $($sourceFiles.Count) source files; manifest: Gormlin-Mac-Source/MAC-SOURCE-MANIFEST.txt"
Write-Output "source_commit=$commit source_dirty=$($sourceDirty.ToString().ToLowerInvariant())"
