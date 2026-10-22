[CmdletBinding()]
param(
    [switch]$ForceNpmCi,
    [switch]$NoNpmCi,
    [switch]$SkipFrontend,
    [switch]$SkipGo,
    [string]$OutputPath = 'dist/gormlin.exe'
)

$ErrorActionPreference = 'Stop'
$stopwatch = [System.Diagnostics.Stopwatch]::StartNew()

function Invoke-NativeStep {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)]
        [string]$Step,

        [Parameter(Mandatory)]
        [string]$FilePath,

        [string[]]$Arguments = @(),

        [switch]$CaptureOutput
    )

    Write-Host "==> $Step"
    try {
        if ($CaptureOutput) {
            $output = & $FilePath @Arguments
        }
        else {
            & $FilePath @Arguments
        }
    }
    catch {
        throw "$Step failed to start: $($_.Exception.Message)"
    }

    $exitCode = $LASTEXITCODE
    if ($exitCode -ne 0) {
        throw "$Step failed with exit code $exitCode"
    }

    if ($CaptureOutput) {
        return ((@($output) -join [Environment]::NewLine).Trim())
    }
}

function Invoke-InDirectory {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)]
        [string]$Path,

        [Parameter(Mandatory)]
        [scriptblock]$Action
    )

    Push-Location -LiteralPath $Path
    try {
        & $Action
    }
    finally {
        Pop-Location
    }
}

try {
    $repoRoot = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
    Write-Host "REPO ROOT: $repoRoot"

    Push-Location -LiteralPath $repoRoot
    try {
        $frontendDir = Join-Path $repoRoot 'frontend'
        $frontendDist = Join-Path $frontendDir 'dist'
        $nodeModules = Join-Path $frontendDir 'node_modules'
        $packageLock = Join-Path $frontendDir 'package-lock.json'
        $assetDist = Join-Path $repoRoot 'internal/assets/dist'
        $placeholder = Join-Path $assetDist 'PLACEHOLDER.txt'
        $exePath = if ([System.IO.Path]::IsPathRooted($OutputPath)) {
            [System.IO.Path]::GetFullPath($OutputPath)
        } else {
            [System.IO.Path]::GetFullPath((Join-Path $repoRoot $OutputPath))
        }

    $nodeVersion = 'SKIPPED (-SkipFrontend)'
    $npmVersion = 'SKIPPED (-SkipFrontend)'
    $goVersion = 'SKIPPED (-SkipGo)'
    if (-not $SkipFrontend) {
        if (-not (Test-Path -LiteralPath $frontendDir -PathType Container)) {
            throw "STEP frontend: directory is missing: $frontendDir"
        }
        if (-not (Test-Path -LiteralPath $packageLock -PathType Leaf)) {
            throw "STEP frontend dependency check: package-lock.json is missing: $packageLock"
        }

        $runNpmCi = $ForceNpmCi
        if (-not $runNpmCi -and -not (Test-Path -LiteralPath $nodeModules -PathType Container)) {
            $runNpmCi = $true
        }
        elseif (-not $runNpmCi) {
            $lockTime = (Get-Item -LiteralPath $packageLock).LastWriteTimeUtc
            $modulesTime = (Get-Item -LiteralPath $nodeModules).LastWriteTimeUtc
            $runNpmCi = $lockTime -gt $modulesTime
        }
        if ($NoNpmCi) {
            $runNpmCi = $false
        }

        if ($runNpmCi) {
            Invoke-InDirectory -Path $frontendDir -Action {
                Invoke-NativeStep -Step 'frontend npm ci' -FilePath 'npm' -Arguments @('ci')
            }
        }
        else {
            Write-Host '==> frontend npm ci (skipped)'
        }

        Invoke-InDirectory -Path $frontendDir -Action {
            Invoke-NativeStep -Step 'frontend npm run build' -FilePath 'npm' -Arguments @('run', 'build')
        }

        try {
            Write-Host '==> copy frontend bundle to internal/assets/dist'
            if (-not (Test-Path -LiteralPath $frontendDist -PathType Container)) {
                throw "build output is missing: $frontendDist"
            }
            if (-not (Test-Path -LiteralPath $assetDist -PathType Container)) {
                New-Item -ItemType Directory -Path $assetDist -Force | Out-Null
            }

            # Only generated assets in this checkout may be removed. Refuse a
            # junction anywhere below internal or in the generated output.
            foreach ($assetAncestor in @('internal', 'internal/assets', 'internal/assets/dist')) {
                $assetDirectory = Get-Item -LiteralPath (Join-Path $repoRoot $assetAncestor) -Force
                if (($assetDirectory.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) {
                    throw "Generated asset cleanup cannot traverse a linked directory: $($assetDirectory.FullName)"
                }
            }
            if (@(Get-ChildItem -LiteralPath $assetDist -Recurse -Force |
                Where-Object { ($_.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0 }).Count -gt 0) {
                throw "Generated asset cleanup found a linked entry inside $assetDist"
            }

            Get-ChildItem -LiteralPath $assetDist -Force |
                Where-Object { $_.Name -ne 'PLACEHOLDER.txt' } |
                ForEach-Object { Remove-Item -LiteralPath $_.FullName -Recurse -Force }
            Get-ChildItem -LiteralPath $frontendDist -Force |
                Where-Object { $_.Name -ne 'PLACEHOLDER.txt' } |
                ForEach-Object { Copy-Item -LiteralPath $_.FullName -Destination $assetDist -Recurse -Force }
        }
        catch {
            throw "STEP frontend bundle copy failed: $($_.Exception.Message)"
        }
        $nodeVersion = Invoke-NativeStep -Step 'frontend node --version' -FilePath 'node' `
            -Arguments @('--version') -CaptureOutput
        $npmVersion = Invoke-NativeStep -Step 'frontend npm --version' -FilePath 'npm' `
            -Arguments @('--version') -CaptureOutput
    }
    else {
        Write-Host '==> frontend build and asset copy (skipped; placeholder and bundle are untouched)'
    }

    $gitDescribe = Invoke-NativeStep -Step 'git describe' -FilePath 'git' `
        -Arguments @('describe', '--always', '--dirty') -CaptureOutput
    $gitCommit = Invoke-NativeStep -Step 'git rev-parse --short=12 HEAD' -FilePath 'git' `
        -Arguments @('rev-parse', '--short=12', 'HEAD') -CaptureOutput
    $cefPin = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'cef\pin.json') -Raw | ConvertFrom-Json
    $cefBuild = $cefPin.platforms.'windows-x64'.artifact
    $cefPinPath = Join-Path $repoRoot ((Join-Path $cefPin.sdkDirectory '.pin').Replace('/', '\'))
    if ((Test-Path -LiteralPath $cefPinPath -PathType Leaf) -and
        (Get-Content -LiteralPath $cefPinPath -Raw).Trim() -ne $cefBuild) {
        throw "CEF SDK pin differs from tools/cef/pin.json: $cefPinPath"
    }
    $buildTime = [DateTimeOffset]::UtcNow.ToString(
        "yyyy-MM-dd'T'HH:mm:ss'Z'",
        [Globalization.CultureInfo]::InvariantCulture
    )
    $goBuilt = $false
    $gccVersionLine = 'SKIPPED (-SkipGo)'
    $cefDistSize = 'SKIPPED (-SkipGo)'
    if (-not $SkipGo) {
        $goVersion = Invoke-NativeStep -Step 'go version' -FilePath 'go' `
            -Arguments @('version') -CaptureOutput
        $ldflags = "-s -w -X github.com/jeffpierce/gormlin/internal/assets.BuildVersion=$gitDescribe -X github.com/jeffpierce/gormlin/internal/assets.BuildTime=$buildTime -X github.com/jeffpierce/gormlin/internal/assets.BuildCommit=$gitCommit -X github.com/jeffpierce/gormlin/internal/assets.CEFBuild=$cefBuild"

        # CGO_ENABLED must be 1: the browser host embeds CEF (cef_binary, C
        # API) via cgo bindings, so a pure-Go toolchain cannot link it. This
        # is separate from internal/ledger, which deliberately stays on
        # modernc.org/sqlite (pure Go, see internal/ledger/open.go:22) --
        # operational-ledger-contract.v1.md allows 'or documented toolchain
        # cost' for other subsystems, and the ledger itself is unaffected by
        # cgo being on here. See tools/build-cgo.ps1 for CC/CEF resolution.
        . (Join-Path $PSScriptRoot 'build-cgo.ps1')
        $outputDirectory = Split-Path -Parent $exePath
        if ([string]::IsNullOrWhiteSpace($outputDirectory)) {
            throw "STEP cgo runtime staging: executable output has no parent directory: $exePath"
        }
        if (-not (Test-Path -LiteralPath $outputDirectory -PathType Container)) {
            New-Item -ItemType Directory -Path $outputDirectory -Force | Out-Null
        }
        $cgo = Resolve-CgoBuildInputs -RepoRoot $repoRoot -ToolsDir $PSScriptRoot -OutputPath $exePath
        $ccPath = $cgo.CcPath
        $gccVersionLine = $cgo.GccVersionLine
        $cefDistSize = $cgo.CefDistSize
        $cefCflags = $cgo.CefCflags

        $oldCgoEnabled = $env:CGO_ENABLED
        $oldCc = $env:CC
        $oldCgoCflags = $env:CGO_CFLAGS
        try {
            # cgo is on: the CEF browser host needs it. See comment above.
            $env:CGO_ENABLED = '1'
            $env:CC = $ccPath
            $env:CGO_CFLAGS = (($cefCflags + ' ' + $oldCgoCflags).Trim())
            # Keep the console subsystem: stdout/stderr receipts stay visible for witnesses.
            Invoke-NativeStep -Step 'go build' -FilePath 'go' -Arguments @(
                'build',
                '-trimpath',
                '-ldflags',
                $ldflags,
                '-o',
                $exePath,
                './cmd/gormlin'
            )
            $goBuilt = $true
        }
        finally {
            $env:CGO_ENABLED = $oldCgoEnabled
            $env:CC = $oldCc
            $env:CGO_CFLAGS = $oldCgoCflags
        }
    }
    else {
        Write-Host '==> go build (skipped; -SkipGo)'
    }

    $gitSha = Invoke-NativeStep -Step 'git rev-parse --short HEAD' -FilePath 'git' `
        -Arguments @('rev-parse', '--short', 'HEAD') -CaptureOutput
    $gitStatus = Invoke-NativeStep -Step 'git status' -FilePath 'git' `
        -Arguments @('status', '--porcelain', '--untracked-files=all') -CaptureOutput
    $dirty = -not [String]::IsNullOrWhiteSpace($gitStatus)

    $bundleFiles = @()
    if (Test-Path -LiteralPath $assetDist -PathType Container) {
        $bundleFiles = @(Get-ChildItem -LiteralPath $assetDist -File -Recurse -Force | Sort-Object FullName)
    }
    $placeholderPresent = Test-Path -LiteralPath $placeholder -PathType Leaf

    $exeHash = $null
    $exeSize = $null
    if ($goBuilt) {
        if (-not (Test-Path -LiteralPath $exePath -PathType Leaf)) {
            throw "STEP executable receipt: Go build reported success but output is missing: $exePath"
        }
        $exeHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $exePath).Hash.ToLowerInvariant()
        $exeSize = (Get-Item -LiteralPath $exePath).Length
    }

    Write-Host ''
    Write-Host '===== BUILD RECEIPT ====='
    Write-Host "Git SHA: $gitSha"
    Write-Host "Dirty: $dirty"
    Write-Host "Git describe: $gitDescribe"
    Write-Host "Node: $nodeVersion"
    Write-Host "npm: $npmVersion"
    Write-Host "Go: $goVersion"
    Write-Host "gcc: $gccVersionLine"
    Write-Host "dist/cef size: $cefDistSize"
    Write-Host "Build version: $gitDescribe"
    Write-Host "Build time: $buildTime"
    Write-Host "PLACEHOLDER.txt present: $placeholderPresent"
    Write-Host 'Bundle files:'
    if ($bundleFiles.Count -eq 0) {
        Write-Host '  (none observed)'
    }
    else {
        foreach ($file in $bundleFiles) {
            # Substring, not [IO.Path]::GetRelativePath: that method is .NET
            # Core only and Windows PowerShell 5.1 (the stock interpreter this
            # script runs under) does not have it. Separator flavor does not
            # matter for the length arithmetic.
            $relativePath = $file.FullName.Substring($assetDist.Length).TrimStart('\', '/')
            Write-Host ("  {0} ({1} bytes)" -f $relativePath, $file.Length)
        }
    }
    if ($goBuilt) {
        Write-Host "Executable: $exePath"
        Write-Host "Executable SHA256: $exeHash"
        Write-Host "Executable size: $exeSize bytes"
    }
    else {
        Write-Host 'Executable: SKIPPED (-SkipGo; no executable observed from this run)'
    }
    Write-Host ("Elapsed seconds: {0}" -f $stopwatch.Elapsed.TotalSeconds.ToString('F2', [Globalization.CultureInfo]::InvariantCulture))
        Write-Host '========================='
    }
    finally {
        Pop-Location
    }
}
catch {
    Write-Error "BUILD FAILED: $($_.Exception.Message)"
    exit 1
}
