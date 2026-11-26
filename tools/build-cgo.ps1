#Requires -Version 5.1
# Helper for tools/build.ps1: resolves the pinned cgo compiler, ensures CEF is
# fetched beside the exe, and links the executable's application manifest.
# Split out of build.ps1 to keep that file under the 300-line convention.
#
# Exposes these functions, called via dot-sourcing:
#   . (Join-Path $PSScriptRoot 'build-cgo.ps1')
#   $cgo = Resolve-CgoBuildInputs -RepoRoot $repoRoot -ToolsDir $PSScriptRoot -OutputPath $exe
#     -> @{ CcPath; GccVersionLine; CefDistSize; CefCflags }
#   $manifest = New-ExecutableManifestObject -CcPath $cgo.CcPath -ToolsDir $PSScriptRoot -WorkDir $dir
#     -> @{ Windres; ExtLdflags }
#   Test-ExecutableManifest -Windres $manifest.Windres -ExePath $exe
$ErrorActionPreference = 'Stop'

function Resolve-CgoBuildInputs {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)]
        [string]$RepoRoot,

        [Parameter(Mandatory)]
        [string]$ToolsDir,
        [Parameter(Mandatory)]
        [string]$OutputPath
    )

    # Resolve a pinned gcc for cgo. CGO_ENABLED must be 1: the browser host
    # embeds CEF (cef_binary, C API) via cgo bindings, so a pure-Go toolchain
    # cannot link it. This is separate from internal/ledger, which
    # deliberately stays on modernc.org/sqlite (pure Go, see
    # internal/ledger/open.go:22) -- other subsystems may take a documented
    # toolchain cost, and the ledger itself is unaffected by cgo being on here.
    $ccPath = $null
    if ($env:GORMLIN_CC) {
        $ccPath = $env:GORMLIN_CC
    }
    else {
        $gccCmd = Get-Command gcc -ErrorAction SilentlyContinue
        if ($gccCmd) {
            $ccPath = $gccCmd.Source
        }
        else {
            $winlibsGcc = Get-ChildItem `
                "$env:LOCALAPPDATA\Microsoft\WinGet\Packages\BrechtSanders.WinLibs.POSIX.UCRT_*\mingw64\bin\gcc.exe" `
                -ErrorAction SilentlyContinue | Select-Object -First 1
            if ($winlibsGcc) {
                $ccPath = $winlibsGcc.FullName
            }
        }
    }
    if (-not $ccPath) {
        throw 'STEP cgo toolchain: no gcc found. Set $env:GORMLIN_CC, put gcc on PATH, or run: winget install BrechtSanders.WinLibs.POSIX.UCRT'
    }
    $gccVersionLine = ((& $ccPath '--version') -join [Environment]::NewLine).Trim().Split([Environment]::NewLine)[0]

    # Keep the compile SDK separate from each staged executable runtime.
    # Place the runtime beside this build's executable, so custom output paths
    # never read from or overwrite the shared dist/cef package.
    $pin = Get-Content -LiteralPath (Join-Path $ToolsDir 'cef\pin.json') -Raw | ConvertFrom-Json
    $platformPin = $pin.platforms.'windows-x64'
    $cefBuild = $platformPin.artifact
    $cefOutputPath = [System.IO.Path]::GetFullPath($OutputPath)
    $outputDirectory = Split-Path -Parent $cefOutputPath
    if ([string]::IsNullOrWhiteSpace($outputDirectory)) {
        throw "STEP cgo runtime staging: executable output has no parent directory: $OutputPath"
    }
    $cefDistDir = Join-Path $outputDirectory 'cef'
    $cefDistLibcef = Join-Path $cefDistDir 'libcef.dll'
    $cefDistPin = Join-Path $cefDistDir '.pin'
    $cefSdkRoot = (& node (Join-Path $ToolsDir 'cef\pin.mjs') sdk-cache-path windows-x64).Trim()
    if ($LASTEXITCODE -ne 0 -or [string]::IsNullOrWhiteSpace($cefSdkRoot)) { throw 'Could not resolve the immutable Windows CEF SDK cache path.' }
    # The fetcher checks/installs the exact SDK pin and validates the target
    # runtime. A valid SDK is reused; a stale/incomplete runtime target fails
    # before any copy, and an absent target is staged beside the executable.
    # Its output and errors go to the host, so the build log records them and
    # they never become part of this function's return value. Failure is the
    # exit code; Continue keeps Windows PowerShell from stopping on the first
    # stderr line.
    & {
        $ErrorActionPreference = 'Continue'
        $fetchArgs = @('-DistPath', $cefDistDir)
        if ($env:GORMLIN_CEF_HOOK_DIST) { $fetchArgs += @('-HookDist', $env:GORMLIN_CEF_HOOK_DIST) }
        & powershell -NoProfile -File (Join-Path $ToolsDir 'fetch-cef.ps1') @fetchArgs 2>&1
    } | ForEach-Object { Write-Host "$_" }
    if ($LASTEXITCODE -ne 0) { throw "fetch-cef failed with exit code $LASTEXITCODE" }
    if (-not (Test-Path -LiteralPath (Join-Path $cefSdkRoot 'include\cef_api_hash.h') -PathType Leaf) -or
        -not (Test-Path -LiteralPath (Join-Path $cefSdkRoot '.pin') -PathType Leaf) -or
        (Get-Content -LiteralPath (Join-Path $cefSdkRoot '.pin') -Raw).Trim() -ne $cefBuild) {
        throw "fetch-cef did not provide the pinned CEF compile SDK: $cefSdkRoot"
    }
    $apiVersions = Get-Content -LiteralPath (Join-Path $cefSdkRoot 'include\cef_api_versions.h') -Raw
    $apiMatch = [regex]::Match($apiVersions, '(?m)^#define\s+CEF_API_VERSION_LAST\s+CEF_API_VERSION_(\d+)\s*$')
    if (-not $apiMatch.Success -or [int]$apiMatch.Groups[1].Value -ne [int]$pin.apiVersion) {
        throw "CEF SDK API version does not match tools/cef/pin.json (expected $($pin.apiVersion)): $cefSdkRoot"
    }
    if (-not (Test-Path -LiteralPath $cefDistLibcef -PathType Leaf) -or
        -not (Test-Path -LiteralPath $cefDistPin -PathType Leaf) -or
        (Get-Content -LiteralPath $cefDistPin -Raw).Trim() -ne $cefBuild) {
        throw "fetch-cef did not stage the pinned CEF runtime beside the executable: $cefDistDir"
    }

    $cefDistSize = 'unknown'
    if (Test-Path -LiteralPath $cefDistDir -PathType Container) {
        $cefBytes = (Get-ChildItem -LiteralPath $cefDistDir -File -Recurse -Force |
            Measure-Object -Property Length -Sum).Sum
        $cefDistSize = "$cefBytes bytes"
    }

    $cefCacheSalt = (& node (Join-Path $ToolsDir 'cef\pin.mjs') cache-salt windows-x64).Trim()
    if ($LASTEXITCODE -ne 0 -or $cefCacheSalt -notmatch '^GORMLIN_CEF_PIN_[A-F0-9]{64}$') { throw 'Could not resolve the CEF archive-derived CGO cache salt.' }
    # Product C files include paths such as "include/capi/cef_app_capi.h",
    # so the search root is the SDK root (the parent of include/).
    $cefInclude = ([System.IO.Path]::GetFullPath($cefSdkRoot)).Replace('\', '/')
    # Quote the whole field: Go splits CGO_CFLAGS with cmd/internal/quoted,
    # which only honors a quote that starts a field; -I"path" would reach gcc
    # with literal quote characters and the include root would not resolve.
    $cefCflags = ('"-I' + $cefInclude + '" -D' + $cefCacheSalt)
    return @{
        CcPath         = $ccPath
        GccVersionLine = $gccVersionLine
        CefDistSize    = $cefDistSize
        CefCflags      = $cefCflags
    }
}

# The executable's application manifest is tools/windows/gormlin.exe.manifest.
# gcc links an object named default-manifest.o into every executable and looks
# for it in each -B directory before its own library directory. This compiles
# the manifest, with the windres beside the C compiler, into that object in
# WorkDir and returns the linker flag that puts WorkDir first, so the
# executable carries this manifest alone. The toolchain's own default manifest
# declares no Windows version, and it cannot be overridden from a .syso: ld
# then keeps both manifests (".rsrc merge failure: multiple non-default
# manifests").
function New-ExecutableManifestObject {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)]
        [string]$CcPath,

        [Parameter(Mandatory)]
        [string]$ToolsDir,

        [Parameter(Mandatory)]
        [string]$WorkDir
    )

    # Tool errors are read from the exit code; Continue keeps Windows
    # PowerShell from stopping on the first line a tool writes to stderr.
    $ErrorActionPreference = 'Continue'
    $manifestDir = Join-Path $ToolsDir 'windows'
    $windres = Join-Path (Split-Path -Parent $CcPath) 'windres.exe'
    if (-not (Test-Path -LiteralPath $windres -PathType Leaf)) {
        throw "STEP executable manifest: windres.exe is not beside the C compiler: $windres"
    }
    New-Item -ItemType Directory -Path $WorkDir -Force | Out-Null
    $object = Join-Path $WorkDir 'default-manifest.o'
    & $windres --include-dir $manifestDir -i (Join-Path $manifestDir 'gormlin-manifest.rc') -O coff -o $object 2>&1 |
        ForEach-Object { Write-Host "$_" }
    if ($LASTEXITCODE -ne 0) { throw "STEP executable manifest: windres failed with exit code $LASTEXITCODE" }

    # gcc splits the -B folder at spaces when it puts default-manifest.o on
    # the link line, so a folder whose path has spaces goes by its short name.
    $prefixDir = [System.IO.Path]::GetFullPath($WorkDir)
    if ($prefixDir -match '\s') {
        $prefixDir = (New-Object -ComObject Scripting.FileSystemObject).GetFolder($prefixDir).ShortPath
    }
    if ($prefixDir -match '\s') {
        throw "STEP executable manifest: the folder has spaces in its path and no short name, which the C toolchain cannot link from: $WorkDir"
    }
    $prefix = $prefixDir.Replace('\', '/').TrimEnd('/') + '/'
    $expected = [System.IO.Path]::GetFullPath((Join-Path $prefixDir 'default-manifest.o'))
    $toolchainDefault = [System.IO.Path]::GetFullPath(((& $CcPath '-print-file-name=default-manifest.o') -join '').Trim())
    $linked = ((& $CcPath "-B$prefix" '-print-file-name=default-manifest.o') -join '').Trim()
    if ([System.IO.Path]::GetFullPath($linked) -ne $expected) {
        throw "STEP executable manifest: with -B$prefix gcc links $linked instead of $expected"
    }
    Write-Host "manifest: the link takes $expected (tools/windows/gormlin.exe.manifest) in place of the toolchain's $toolchainDefault"
    return @{
        Windres    = $windres
        ExtLdflags = "-extldflags -B$prefix"
    }
}

# Reads the application manifest back out of the linked executable with the
# toolchain's windres. The build fails unless the executable carries exactly
# one manifest and it declares Windows 10 and 11; without that, Windows
# reports version 6.2 to every Gormlin process.
function Test-ExecutableManifest {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)]
        [string]$Windres,

        [Parameter(Mandatory)]
        [string]$ExePath
    )

    $ErrorActionPreference = 'Continue'
    $windows10 = '{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}'
    $resources = (& $Windres -J coff -O rc -i $ExePath 2>&1 | ForEach-Object { "$_" }) -join "`n"
    if ($LASTEXITCODE -ne 0) {
        throw "STEP executable manifest check: windres could not read $ExePath (exit code $LASTEXITCODE): $resources"
    }
    $manifests = [regex]::Matches($resources, '/\* RT_MANIFEST \*/').Count
    $declared = @([regex]::Matches($resources, 'supportedOS Id=""(\{[0-9A-Fa-f-]+\})""') |
        ForEach-Object { $_.Groups[1].Value })
    $declaredText = if ($declared.Count -gt 0) { $declared -join ' ' } else { 'none' }
    Write-Host "manifest: $ExePath carries $manifests manifest resource(s); supportedOS $declaredText"
    if ($manifests -ne 1 -or $declared -notcontains $windows10) {
        throw "STEP executable manifest check: $ExePath must carry one manifest that declares Windows 10 and 11 ($windows10)"
    }
}
