#Requires -Version 5.1
# Fetches the exact CEF binary distribution pinned for the product build and
# stages the immutable compile SDK in a version-keyed user cache. Binaries are
# never committed; this script is the reproduction path.
#
# Layout produced:
#   <user-cache>/<artifact>/  extracted distribution root (include/, Release/, Resources/, ...)
#   <user-cache>/<artifact>/Release/ libcef.dll etc., with Resources/* copied in so the
#                             default module-relative resource lookup works.
#
# -Dist copies CEF beside the repository's default dist executable. -DistPath
# selects the `cef` directory beside a custom executable output path. Existing
# mismatched or linked runtime targets are preserved and rejected.
[CmdletBinding()]
param(
    [switch]$Dist,
    [string]$DistPath,
    [string]$HookDist
)

$ErrorActionPreference = 'Stop'

$RepoRoot = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
$Pin = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'cef\pin.json') -Raw | ConvertFrom-Json
$PinTool = Join-Path $PSScriptRoot 'cef\pin.mjs'
$PlatformPin = $Pin.platforms.'windows-x64'
$Build = $PlatformPin.artifact
$Archive = $PlatformPin.archive
$Url = $PlatformPin.url
$Sha1 = $PlatformPin.checksums.sha1
$Sha256 = $PlatformPin.checksums.sha256
$Dest = (& node $PinTool sdk-cache-path windows-x64).Trim()
if ($LASTEXITCODE -ne 0 -or [string]::IsNullOrWhiteSpace($Dest)) { throw 'Could not resolve the manifest-keyed Windows CEF SDK cache path.' }
$Root = Split-Path -Parent $Dest
$Tar = Join-Path $Root $Archive
$PinFile = Join-Path $Dest '.pin'

if (-not (Test-Path -LiteralPath $env:LOCALAPPDATA -PathType Container)) { throw 'LOCALAPPDATA is unavailable; cannot stage the immutable CEF SDK cache.' }
$localRoot = Get-Item -LiteralPath $env:LOCALAPPDATA -Force
if (($localRoot.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0 -or
    -not [string]::Equals((Resolve-Path -LiteralPath $env:LOCALAPPDATA).Path.TrimEnd('\'), [IO.Path]::GetFullPath($env:LOCALAPPDATA).TrimEnd('\'), [StringComparison]::OrdinalIgnoreCase)) {
    throw "CEF SDK cache root is linked or resolves unexpectedly; refusing to write: $env:LOCALAPPDATA"
}
$cacheParent = Split-Path -Parent $Root
if (-not (Test-Path -LiteralPath $cacheParent)) { New-Item -ItemType Directory -Path $cacheParent | Out-Null }
if (Test-Path -LiteralPath $cacheParent) {
    $cacheParentItem = Get-Item -LiteralPath $cacheParent -Force
    if (($cacheParentItem.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) { throw "CEF SDK cache parent is linked; refusing to write: $cacheParent" }
}
if (-not (Test-Path -LiteralPath $Root)) { New-Item -ItemType Directory -Path $Root | Out-Null }
$rootItem = Get-Item -LiteralPath $Root -Force
$rootResolved = (Resolve-Path -LiteralPath $Root).Path.TrimEnd('\')
$rootExpected = [System.IO.Path]::GetFullPath($Root).TrimEnd('\')
$sdkRootLinked = (($rootItem.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) -or
    -not [string]::Equals($rootResolved, $rootExpected, [StringComparison]::OrdinalIgnoreCase)
if ($sdkRootLinked) { throw "CEF SDK cache root is linked or resolves unexpectedly; refusing to write: $Root" }

$DistCef = $null
$DistAlreadyReady = $false
$requiredRuntime = @(
    'libcef.dll', 'chrome_elf.dll', 'icudtl.dat', 'resources.pak',
    'locales\en-US.pak'
)
$hookLibrary = $null
if ($HookDist) {
    if (-not ($Dist -or $DistPath)) { throw '-HookDist requires -Dist or -DistPath.' }
    $HookDist = [IO.Path]::GetFullPath($HookDist)
    $hookLibrary = Join-Path $HookDist 'Release\libcef.dll'
    & node $PinTool verify-hook-dist windows-x64 $HookDist
    if ($LASTEXITCODE -ne 0) { throw "Custom CEF runtime verification failed: $HookDist" }
}

function Assert-PinnedSdk {
    param([Parameter(Mandatory)][string]$SdkRoot)
    $marker = (Get-Content -LiteralPath (Join-Path $SdkRoot '.pin') -Raw).Trim()
    if ($marker -ne $Build) { throw "CEF SDK marker mismatch: expected $Build, found $marker" }
    $archiveMarker = (Get-Content -LiteralPath (Join-Path $SdkRoot '.archive.sha256') -Raw).Trim().ToLowerInvariant()
    if ($archiveMarker -ne $Sha256.ToLowerInvariant()) { throw "CEF SDK archive marker mismatch: expected $Sha256, found $archiveMarker" }
    $versionsHeader = Get-Content -LiteralPath (Join-Path $SdkRoot 'include\cef_api_versions.h') -Raw
    $apiMatch = [regex]::Match($versionsHeader, '(?m)^#define\s+CEF_API_VERSION_LAST\s+CEF_API_VERSION_(\d+)\s*$')
    if (-not $apiMatch.Success -or [int]$apiMatch.Groups[1].Value -ne [int]$Pin.apiVersion) {
        $found = if ($apiMatch.Success) { $apiMatch.Groups[1].Value } else { 'missing' }
        throw "CEF API header mismatch: expected CEF_API_VERSION_LAST=$($Pin.apiVersion), found $found"
    }
    foreach ($notice in @($PlatformPin.notices.license, $PlatformPin.notices.credits)) {
        $noticePath = Join-Path $SdkRoot $notice.path
        $actualHash = (Get-FileHash -LiteralPath $noticePath -Algorithm SHA256).Hash.ToLowerInvariant()
        $actualBytes = (Get-Item -LiteralPath $noticePath).Length
        if ($actualHash -ne $notice.sha256 -or $actualBytes -ne [long]$notice.bytes) {
            throw "CEF notice mismatch for $($notice.path): expected $($notice.bytes) bytes/$($notice.sha256), found $actualBytes/$actualHash"
        }
    }
}
if ($Dist -or -not [string]::IsNullOrWhiteSpace($DistPath)) {
    if ([string]::IsNullOrWhiteSpace($DistPath)) {
        $DistCef = Join-Path $RepoRoot 'dist\cef'
    }
    else {
        $DistCef = [System.IO.Path]::GetFullPath($DistPath)
    }
    $distParent = Split-Path -Parent $DistCef
    if (-not (Test-Path -LiteralPath $distParent -PathType Container)) {
        throw "CEF runtime target parent does not exist: $distParent"
    }
    $parentItem = Get-Item -LiteralPath $distParent -Force
    $parentResolved = (Resolve-Path -LiteralPath $distParent).Path.TrimEnd('\')
    $parentExpected = [System.IO.Path]::GetFullPath($distParent).TrimEnd('\')
    if (($parentItem.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0 -or
        -not [string]::Equals($parentResolved, $parentExpected, [StringComparison]::OrdinalIgnoreCase)) {
        throw "CEF runtime target parent is linked; refusing to modify it: $distParent"
    }
    if (Test-Path -LiteralPath $DistCef) {
        $existing = Get-Item -LiteralPath $DistCef -Force
        if (-not $existing.PSIsContainer -or
            ($existing.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) {
            throw "CEF runtime target is not a physical directory; refusing to overwrite: $DistCef"
        }
        $existingPin = Join-Path $DistCef '.pin'
        $existingBuild = if (Test-Path -LiteralPath $existingPin -PathType Leaf) {
            (Get-Content -LiteralPath $existingPin -Raw).Trim()
        } else { '' }
        $runtimeComplete = $true
        foreach ($relative in $requiredRuntime) {
            if (-not (Test-Path -LiteralPath (Join-Path $DistCef $relative))) {
                $runtimeComplete = $false
                break
            }
        }
        if ($existingBuild -ne $Build -or -not $runtimeComplete) {
            throw "CEF runtime target already exists with a different pin or incomplete files; refusing to copy: $DistCef (pin='$existingBuild')"
        }
        if ($hookLibrary) {
            $existingHash = (Get-FileHash -LiteralPath (Join-Path $DistCef 'libcef.dll') -Algorithm SHA256).Hash
            $hookHash = (Get-FileHash -LiteralPath $hookLibrary -Algorithm SHA256).Hash
            if ($existingHash -ne $hookHash) { throw "CEF runtime target differs from requested custom build; select a fresh output path: $DistCef" }
        }
        $DistAlreadyReady = $true
    }
}

$libcefPath = Join-Path $Dest 'Release\libcef.dll'
$sdkHeader = Join-Path $Dest 'include\cef_api_hash.h'
$havePin = (Test-Path -LiteralPath $PinFile) -and ((Get-Content -LiteralPath $PinFile -Raw).Trim() -eq $Build)
if (Test-Path -LiteralPath $Dest) {
    if (((Get-Item -LiteralPath $Dest -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0 -or
        -not $havePin -or -not (Test-Path -LiteralPath $libcefPath -PathType Leaf) -or
        -not (Test-Path -LiteralPath $sdkHeader -PathType Leaf)) {
        throw "CEF SDK destination exists with a different pin or incomplete files; refusing to overwrite: $Dest"
    }
}
if ((Test-Path -LiteralPath $libcefPath) -and $havePin -and (Test-Path -LiteralPath $sdkHeader -PathType Leaf)) {
    Write-Host "cef already present and pin matches ($Build); skipping fetch/extract"
}
else {
    if (-not (Test-Path -LiteralPath $Tar)) {
        Write-Host "downloading $Url"
        curl.exe -sS -L --fail -o $Tar $Url
        if ($LASTEXITCODE -ne 0) { throw "download failed: exit $LASTEXITCODE" }
    }

    $actual = (Get-FileHash -Algorithm SHA256 -Path $Tar).Hash.ToLowerInvariant()
    if ($actual -ne $Sha256.ToLowerInvariant()) {
        throw "sha256 mismatch for $Tar`n  expected $Sha256`n  actual   $actual"
    }
    $actualSha1 = (Get-FileHash -Algorithm SHA1 -Path $Tar).Hash.ToLowerInvariant()
    if ($actualSha1 -ne $Sha1.ToLowerInvariant() -or (Get-Item -LiteralPath $Tar).Length -ne [long]$PlatformPin.archiveBytes) {
        throw "CEF archive metadata mismatch for $Tar (expected $($PlatformPin.archiveBytes) bytes/$Sha1; found $((Get-Item -LiteralPath $Tar).Length) bytes/$actualSha1)"
    }
    Write-Host "sha256 verified: $actual"

    $sdkStage = Join-Path $Root ".cef154-stage-$([guid]::NewGuid().ToString('N'))"
    New-Item -ItemType Directory -Path $sdkStage | Out-Null
    try {
        Write-Host "extracting $Tar into isolated staging directory"
        & tar.exe -xjf $Tar -C $sdkStage
        if ($LASTEXITCODE -ne 0) { throw "tar extract failed: exit $LASTEXITCODE" }
        $stagedSdk = Join-Path $sdkStage $Build
        if (-not (Test-Path -LiteralPath (Join-Path $stagedSdk 'Release\libcef.dll') -PathType Leaf) -or
            -not (Test-Path -LiteralPath (Join-Path $stagedSdk 'include\cef_api_hash.h') -PathType Leaf) -or
            -not (Test-Path -LiteralPath (Join-Path $stagedSdk 'Resources\icudtl.dat') -PathType Leaf)) {
            throw 'Downloaded CEF archive is missing required SDK or runtime files.'
        }
        # Flatten resources only in the private stage; default CEF resource
        # lookup is relative to libcef.dll's directory.
        Copy-Item -Path (Join-Path $stagedSdk 'Resources\*') -Destination (Join-Path $stagedSdk 'Release') -Recurse -Force
        Set-Content -LiteralPath (Join-Path $stagedSdk '.pin') -Value $Build -NoNewline
        Set-Content -LiteralPath (Join-Path $stagedSdk '.archive.sha256') -Value $Sha256 -NoNewline
        Assert-PinnedSdk -SdkRoot $stagedSdk
        if (Test-Path -LiteralPath $Dest) {
            throw "CEF SDK destination appeared during fetch; refusing to overwrite: $Dest"
        }
        [System.IO.Directory]::Move($stagedSdk, $Dest)
    }
    finally {
        if (Test-Path -LiteralPath $sdkStage) {
            $stageItem = Get-Item -LiteralPath $sdkStage -Force
            if (-not $stageItem.PSIsContainer -or
                ($stageItem.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0 -or
                (Split-Path -Parent $stageItem.FullName) -ne $Root) {
                throw "Refusing to remove unexpected CEF SDK staging path: $sdkStage"
            }
            Remove-Item -LiteralPath $sdkStage -Recurse -Force
        }
    }
}

Assert-PinnedSdk -SdkRoot $Dest

Write-Host "cef ready: $Dest"
Get-Item -LiteralPath $libcefPath | Select-Object FullName, Length

if ($DistCef) {
    if ($DistAlreadyReady) {
        Write-Host "CEF runtime already present with matching pin: $DistCef"
    }
    else {
        $runtimeStage = Join-Path (Split-Path -Parent $DistCef) ".cef-runtime-stage-$([guid]::NewGuid().ToString('N'))"
        New-Item -ItemType Directory -Path $runtimeStage | Out-Null
        try {
            $runtimeRoot = if ($HookDist) { $HookDist } else { $Dest }
            Write-Host "staging CEF $($Pin.cefVersion) runtime from $runtimeRoot beside executable: $DistCef"
            Get-ChildItem -LiteralPath (Join-Path $runtimeRoot 'Release') -Force | ForEach-Object {
                Copy-Item -LiteralPath $_.FullName -Destination $runtimeStage -Recurse -Force
            }
            if ($HookDist) {
                Copy-Item -Path (Join-Path $HookDist 'Resources\*') -Destination $runtimeStage -Recurse -Force
                & node $PinTool verify-hook-runtime windows-x64 (Join-Path $runtimeStage 'libcef.dll')
                if ($LASTEXITCODE -ne 0) { throw 'Staged custom CEF runtime verification failed.' }
            }
            Set-Content -LiteralPath (Join-Path $runtimeStage '.pin') -Value $Build -NoNewline
            foreach ($relative in $requiredRuntime) {
                if (-not (Test-Path -LiteralPath (Join-Path $runtimeStage $relative))) {
                    throw "Staged CEF runtime is incomplete: $relative"
                }
            }
            if (Test-Path -LiteralPath $DistCef) {
                throw "CEF runtime target appeared during staging; refusing to overwrite: $DistCef"
            }
            [System.IO.Directory]::Move($runtimeStage, $DistCef)
        }
        finally {
            if (Test-Path -LiteralPath $runtimeStage) {
                $stageItem = Get-Item -LiteralPath $runtimeStage -Force
                if (-not $stageItem.PSIsContainer -or
                    ($stageItem.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0 -or
                    (Split-Path -Parent $stageItem.FullName) -ne (Split-Path -Parent $DistCef)) {
                    throw "Refusing to remove unexpected CEF runtime staging path: $runtimeStage"
                }
                Remove-Item -LiteralPath $runtimeStage -Recurse -Force
            }
        }
        Write-Host "CEF runtime ready: $DistCef"
    }
}
