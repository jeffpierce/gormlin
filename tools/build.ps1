[CmdletBinding()]
param(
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
        $packageLock = Join-Path $frontendDir 'package-lock.json'
        $assetDist = Join-Path $repoRoot 'internal/assets/dist'
        $exePath = if ([System.IO.Path]::IsPathRooted($OutputPath)) {
            [System.IO.Path]::GetFullPath($OutputPath)
        } else {
            [System.IO.Path]::GetFullPath((Join-Path $repoRoot $OutputPath))
        }

        if (-not (Test-Path -LiteralPath $frontendDir -PathType Container)) {
            throw "STEP frontend: directory is missing: $frontendDir"
        }
        if (-not (Test-Path -LiteralPath $packageLock -PathType Leaf)) {
            throw "STEP frontend dependency check: package-lock.json is missing: $packageLock"
        }
        Invoke-InDirectory -Path $frontendDir -Action {
            Invoke-NativeStep -Step 'frontend npm ci' -FilePath 'npm' -Arguments @('ci')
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

        $gitDescribe = Invoke-NativeStep -Step 'git describe' -FilePath 'git' `
            -Arguments @('describe', '--always', '--dirty') -CaptureOutput
        $gitCommit = Invoke-NativeStep -Step 'git rev-parse --short=12 HEAD' -FilePath 'git' `
            -Arguments @('rev-parse', '--short=12', 'HEAD') -CaptureOutput
        $cefPin = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'cef\pin.json') -Raw | ConvertFrom-Json
        $cefBuild = $cefPin.platforms.'windows-x64'.artifact
        $cefPinPath = Join-Path $repoRoot ((Join-Path $cefPin.sdkDirectory '.pin').Replace('/', ''))
        if ((Test-Path -LiteralPath $cefPinPath -PathType Leaf) -and
            (Get-Content -LiteralPath $cefPinPath -Raw).Trim() -ne $cefBuild) {
            throw "CEF SDK pin differs from tools/cef/pin.json: $cefPinPath"
        }
        $buildTime = [DateTimeOffset]::UtcNow.ToString(
            "yyyy-MM-dd'T'HH:mm:ss'Z'",
            [Globalization.CultureInfo]::InvariantCulture
        )
        $ldflags = "-s -w -X github.com/jeffpierce/gormlin/internal/assets.BuildVersion=$gitDescribe -X github.com/jeffpierce/gormlin/internal/assets.BuildTime=$buildTime -X github.com/jeffpierce/gormlin/internal/assets.BuildCommit=$gitCommit -X github.com/jeffpierce/gormlin/internal/assets.CEFBuild=$cefBuild"

        # CGO_ENABLED must be 1: the browser host embeds CEF (cef_binary, C
        # API) via cgo bindings, so a pure-Go toolchain cannot link it. See
        # tools/build-cgo.ps1 for CC/CEF resolution.
        . (Join-Path $PSScriptRoot 'build-cgo.ps1')
        $outputDirectory = Split-Path -Parent $exePath
        if ([string]::IsNullOrWhiteSpace($outputDirectory)) {
            throw "STEP cgo runtime staging: executable output has no parent directory: $exePath"
        }
        if (-not (Test-Path -LiteralPath $outputDirectory -PathType Container)) {
            New-Item -ItemType Directory -Path $outputDirectory -Force | Out-Null
        }
        $cgo = Resolve-CgoBuildInputs -RepoRoot $repoRoot -ToolsDir $PSScriptRoot -OutputPath $exePath

        $oldCgoEnabled = $env:CGO_ENABLED
        $oldCc = $env:CC
        $oldCgoCflags = $env:CGO_CFLAGS
        try {
            $env:CGO_ENABLED = '1'
            $env:CC = $cgo.CcPath
            $env:CGO_CFLAGS = (($cgo.CefCflags + ' ' + $oldCgoCflags).Trim())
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
        }
        finally {
            $env:CGO_ENABLED = $oldCgoEnabled
            $env:CC = $oldCc
            $env:CGO_CFLAGS = $oldCgoCflags
        }
        if (-not (Test-Path -LiteralPath $exePath -PathType Leaf)) {
            throw "STEP go build reported success but the output is missing: $exePath"
        }
        Write-Host ("Built {0} -> {1} in {2}s" -f $gitDescribe, $exePath, $stopwatch.Elapsed.TotalSeconds.ToString('F2', [Globalization.CultureInfo]::InvariantCulture))
    }
    finally {
        Pop-Location
    }
}
catch {
    Write-Error "BUILD FAILED: $($_.Exception.Message)"
    exit 1
}
