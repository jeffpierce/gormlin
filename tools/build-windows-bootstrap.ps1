# Resource customization of the final GUI launcher, before signing.
function New-WindowsBootstrap {
    param([string]$SdkRoot, [string]$Target, [string]$Work, [string]$BuildVersion)
    $bootstrap = Join-Path $SdkRoot 'Release/bootstrap.exe'
    if (-not (Test-Path -LiteralPath $bootstrap -PathType Leaf)) {
        throw "Pinned CEF SDK did not ship bootstrap.exe: $bootstrap"
    }
    Copy-Item -LiteralPath $bootstrap -Destination $Target
    # The official CEF utility is not in the minimal SDK. Pin the upstream
    # source and verify the file before running it. This pin is independent
    # of the CEF API ABI; it edits resources, never loads the target as code.
    $resourceCommit = '1052985ac244bba8c98b0b779cedfe33c992429e'
    $resourceSha256 = 'f06b2a7dd567f75a2e2137d9fd9b5bbe22f47db35a9896b7ba43dad114ab1c02'
    $resourceTool = Join-Path $Work 'embed_resource.py'
    Invoke-WebRequest -UseBasicParsing -Uri "https://raw.githubusercontent.com/chromiumembedded/cef/$resourceCommit/tools/embed_resource.py" -OutFile $resourceTool
    if ((Get-FileHash -LiteralPath $resourceTool -Algorithm SHA256).Hash -ine $resourceSha256) {
        throw 'CEF resource utility SHA-256 mismatch; not executing it'
    }
    Invoke-NativeStep -Step 'stamp bootstrap icon, version and manifest' -FilePath 'python' -Arguments @(
        (Join-Path $PSScriptRoot 'windows/stamp-bootstrap.py'),
        $resourceTool, $Target, (Join-Path $PSScriptRoot 'icons/gormlin.ico'),
        (Join-Path $PSScriptRoot 'windows/gormlin.exe.manifest'), $BuildVersion
    )
}
