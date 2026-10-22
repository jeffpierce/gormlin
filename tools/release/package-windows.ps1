#Requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Version,
    [Parameter(Mandatory)][string]$BuildVersion,
    [string]$AppLicensePath,
    [Parameter(Mandatory)][string[]]$CefNoticePaths,
    [string]$ExePath,
    [string]$CefPath,
    [string]$CefPinPath,
    [string]$OutputDir
)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.IO.Compression.FileSystem
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$pin = Get-Content -LiteralPath (Join-Path $PSScriptRoot '..\cef\pin.json') -Raw | ConvertFrom-Json
$platformPin = $pin.platforms.'windows-x64'
if (-not $AppLicensePath) { $AppLicensePath = Join-Path $repo 'LICENSE' }
if (-not $ExePath) { $ExePath = Join-Path $repo 'dist\gormlin.exe' }
if (-not $CefPath) { $CefPath = Join-Path $repo 'dist\cef' }
if (-not $CefPinPath) { $CefPinPath = Join-Path $CefPath '.pin' }
if (-not $OutputDir) { $OutputDir = Join-Path $repo 'dist\packages' }
if ($Version -notmatch '^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$') { throw 'Version must be an explicit SemVer-like release version.' }
if (-not (Test-Path -LiteralPath $ExePath -PathType Leaf)) { throw "Built executable not found: $ExePath" }
if (-not (Test-Path -LiteralPath $CefPath -PathType Container)) { throw "Resolved CEF runtime directory not found: $CefPath" }
if (-not (Test-Path -LiteralPath $AppLicensePath -PathType Leaf)) { throw "Application license file not found: $AppLicensePath" }
foreach ($notice in $CefNoticePaths) { if (-not (Test-Path -LiteralPath $notice -PathType Leaf)) { throw "CEF notice file not found: $notice" } }
$reported = ((& $ExePath '--version') -join ' ').Trim()
if ($LASTEXITCODE -ne 0 -or $reported -notmatch ('\b' + [Regex]::Escape($BuildVersion) + '\s*$')) { throw "Executable version mismatch: expected=$BuildVersion actual=$reported" }
foreach ($required in @('libcef.dll','chrome_elf.dll','icudtl.dat','resources.pak','locales')) {
    if (-not (Test-Path -LiteralPath (Join-Path $CefPath $required))) { throw "CEF runtime is incomplete: missing $required" }
}
if (-not (Test-Path -LiteralPath $CefPinPath -PathType Leaf)) { throw "Pinned CEF build marker not found: $CefPinPath" }
$cefBuild = (Get-Content -LiteralPath $CefPinPath -Raw).Trim()
if (-not $cefBuild) { throw 'CEF build marker is empty.' }
if ($cefBuild -ne $platformPin.artifact) { throw "Runtime CEF pin differs from tools/cef/pin.json: expected=$($platformPin.artifact) actual=$cefBuild" }
foreach ($notice in @($platformPin.notices.license, $platformPin.notices.credits)) {
    $source = @($CefNoticePaths | Where-Object { (Split-Path -Leaf $_) -ceq $notice.path }) | Select-Object -First 1
    if (-not $source) { throw "Required pinned CEF notice is missing: $($notice.path)" }
    $noticeHash = (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash.ToLowerInvariant()
    $noticeBytes = (Get-Item -LiteralPath $source).Length
    if ($noticeHash -ne $notice.sha256 -or $noticeBytes -ne [long]$notice.bytes) {
        throw "CEF notice differs from tools/cef/pin.json: $($notice.path) expected=$($notice.bytes)/$($notice.sha256) actual=$noticeBytes/$noticeHash"
    }
}

$output = [IO.Path]::GetFullPath($OutputDir)
New-Item -ItemType Directory -Path $output -Force | Out-Null
$work = Join-Path $output ('.windows-package-' + [Guid]::NewGuid().ToString('N'))
$payload = Join-Path $work 'payload'
New-Item -ItemType Directory -Path (Join-Path $payload 'cef') -Force | Out-Null
try {
    Copy-Item -LiteralPath $ExePath -Destination (Join-Path $payload 'gormlin.exe')
    $cefRoot = [IO.Path]::GetFullPath($CefPath)
    Get-ChildItem -LiteralPath $cefRoot -File -Recurse -Force | Where-Object { $_.Extension -ine '.lib' } | ForEach-Object {
        $relative = $_.FullName.Substring($cefRoot.Length).TrimStart('\','/')
        $destination = Join-Path (Join-Path $payload 'cef') $relative
        New-Item -ItemType Directory -Path (Split-Path -Parent $destination) -Force | Out-Null
        Copy-Item -LiteralPath $_.FullName -Destination $destination
    }
    Copy-Item -LiteralPath $AppLicensePath -Destination (Join-Path $payload 'LICENSE.txt')
    $noticeDir = Join-Path $payload 'licenses\cef'
    New-Item -ItemType Directory -Path $noticeDir -Force | Out-Null
    foreach ($notice in $CefNoticePaths) { Copy-Item -LiteralPath $notice -Destination $noticeDir }
    $files = @(Get-ChildItem -LiteralPath $payload -File -Recurse -Force | Sort-Object FullName | ForEach-Object {
        $relative = $_.FullName.Substring($payload.Length).TrimStart('\','/').Replace('\','/')
        [ordered]@{ path = $relative; sha256 = (Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant(); bytes = $_.Length }
    })
    $manifest = [ordered]@{
        schema = 2; platform = 'windows-x64'; version = $Version; buildVersion = $BuildVersion
        cefBuild = $cefBuild; cefVersion = $pin.cefVersion; chromiumVersion = $pin.chromiumVersion
        cefApiVersion = $pin.apiVersion; qualification = $pin.qualification.status; files = $files
    }
    [IO.File]::WriteAllText((Join-Path $payload 'runtime-manifest.json'), ($manifest | ConvertTo-Json -Depth 8), [Text.UTF8Encoding]::new($false))
    $archive = Join-Path $output "gormlin-$Version-windows-x64.zip"
    if (Test-Path -LiteralPath $archive) { throw "Refusing to overwrite package artifact: $archive" }
    [IO.Compression.ZipFile]::CreateFromDirectory($payload, $archive, [IO.Compression.CompressionLevel]::Optimal, $false)
    $result = [ordered]@{ version = $Version; buildVersion = $BuildVersion; platform = 'windows-x64'; cefBuild = $cefBuild; url = $null; sha256 = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash.ToLowerInvariant(); bytes = (Get-Item -LiteralPath $archive).Length; runtimeFileCount = $files.Count }
    [IO.File]::WriteAllText("$archive.json", ($result | ConvertTo-Json -Depth 4), [Text.UTF8Encoding]::new($false))
    Write-Output ($result | ConvertTo-Json -Depth 4)
} finally {
    if (Test-Path -LiteralPath $work) { Remove-Item -LiteralPath $work -Recurse -Force }
}
