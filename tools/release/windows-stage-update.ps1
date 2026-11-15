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
foreach ($helper in @('windows-runtime-paths.ps1', 'windows-runtime-payload.ps1', 'windows-runtime-selection.ps1')) {
    . (Join-Path $PSScriptRoot $helper)
}
$script:Root = Resolve-RuntimeRoot $RuntimeRoot
if (-not $Rollback) {
    if (-not $Version -or -not $BuildVersion -or $Sha256 -notmatch '^[a-fA-F0-9]{64}$') {
        throw 'Install requires Version, BuildVersion, ArtifactUrl and a 64-digit SHA256.'
    }
    Resolve-VersionPath $Version | Out-Null
    $uri = [Uri]$ArtifactUrl
    if (-not $uri.IsAbsoluteUri -or $uri.Scheme -ne 'https' -or $uri.UserInfo) { throw 'Artifacts must use absolute HTTPS URLs without credentials.' }
}
$owner = Open-RuntimeLock
$stage = $null
try {
    $versions = Join-Path $script:Root 'versions'
    Assert-PlainPath $versions
    [IO.Directory]::CreateDirectory($versions) | Out-Null
    $old = Read-RuntimeSelection
    if ($Rollback) { Invoke-RuntimeRollback $old $Version; return }
    $candidate = Join-Path $script:Root ('.stage-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $candidate -ErrorAction Stop | Out-Null
    $stage = $candidate
    $archive = Join-Path $stage 'artifact.zip'
    Write-Output "stage=download version=$Version"
    Invoke-WebRequest -Uri $uri -OutFile $archive -UseBasicParsing
    $actual = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash
    if ($actual -ine $Sha256) { throw "Artifact SHA256 mismatch: expected=$Sha256 actual=$actual" }
    $payload = Join-Path $stage 'payload'
    Expand-RuntimeArchive $archive $payload
    $identity = Assert-RuntimePayload $payload $BuildVersion
    $final = Resolve-VersionPath $Version
    if (Test-Path -LiteralPath $final) {
        $existing = Assert-RuntimePayload $final $BuildVersion $identity.payloadSha256
        if ($existing.payloadSha256 -cne $identity.payloadSha256) { throw "Existing version contains different content; preserved without replacement: $Version" }
        Write-Output "stage=reused-verified version=$Version payload=$($identity.payloadSha256)"
    } else {
        # Directory.Move refuses replacement, unlike Move-Item's directory nesting.
        [IO.Directory]::Move($payload, $final)
        Write-Output "stage=published version=$Version payload=$($identity.payloadSha256)"
    }
    $target = [ordered]@{ version = $Version; buildVersion = $BuildVersion; executable = 'gormlin.exe';
        artifactSha256 = $Sha256.ToLowerInvariant(); payloadSha256 = $identity.payloadSha256;
        executableSha256 = $identity.executableSha256 }
    $previous = $null
    $previousState = $old.previousState
    if ($old.target) {
        if ($old.target.version -ieq $Version) {
            if ($old.target.version -cne $Version -or $old.target.buildVersion -cne $BuildVersion -or
                $old.target.payloadSha256 -cne $target.payloadSha256 -or
                ($old.target.artifactSha256 -and $old.target.artifactSha256 -ine $Sha256)) { throw 'Selected version identity conflicts with requested release; preserved.' }
            $previous = $old.previous
            $previousState = $old.previousState
        } else { $previous = $old.target; $previousState = 'available' }
    }
    Publish-RuntimeSelection (New-RuntimeSelection $target $previous $previousState 'install')
    Write-Output "installed=$Version build=$BuildVersion root=$script:Root"
} finally {
    try {
        if ($stage) {
            try { Remove-OwnedStage $stage }
            catch { Write-Warning "Owned stage retained; cleanup could not be qualified: $stage. $($_.Exception.Message)" }
        }
    } finally { $owner.Dispose() }
}
