#Requires -Version 5.1
[CmdletBinding()]
param([Parameter(Mandatory)][string]$SourceSha256)
$ErrorActionPreference = 'Stop'
if ($PSVersionTable.PSEdition -ne 'Desktop') { throw 'Launcher compilation requires the existing Windows PowerShell 5.1/.NET Framework compiler, not PowerShell 7.' }
. (Join-Path $PSScriptRoot 'windows-runtime-paths.ps1')
$source = Join-Path $PSScriptRoot 'gormlin-launcher.cs'
Assert-PlainPath $source
if ($SourceSha256 -notmatch '^[a-f0-9]{64}$' -or (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash -ine $SourceSha256) { throw 'Launcher source does not match package metadata.' }
$directory = Join-Path $PSScriptRoot "launcher-$SourceSha256"
Assert-PlainPath $directory
$lockPath = Join-Path $PSScriptRoot '.launcher-build.lock'
Assert-PlainPath $lockPath
$owner = [IO.File]::Open($lockPath, [IO.FileMode]::OpenOrCreate, [IO.FileAccess]::ReadWrite, [IO.FileShare]::None)
$stage = $null
try {
    if (Test-Path -LiteralPath $directory) {
        $record = Read-RuntimeJson (Join-Path $directory 'launcher.json')
        $exe = Join-Path $directory 'gormlin-launcher.exe'
        Assert-PlainPath $exe
        if (-not $record -or $record.sourceSha256 -cne $SourceSha256 -or $record.executableSha256 -notmatch '^[a-f0-9]{64}$' -or
            @(Get-ChildItem -LiteralPath $directory -Force).Count -ne 2 -or
            -not (Test-Path -LiteralPath $exe -PathType Leaf) -or (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash -ine $record.executableSha256) {
            throw 'Existing launcher directory is unknown or changed; preserving it without replacement.'
        }
    } else {
        $candidate = Join-Path $PSScriptRoot ('.launcher-stage-' + [Guid]::NewGuid().ToString('N'))
        New-Item -ItemType Directory -Path $candidate -ErrorAction Stop | Out-Null
        $stage = $candidate
        $exe = Join-Path $stage 'gormlin-launcher.exe'
        # No SDK download or optional PowerShell Core feature. The compiler is
        # part of the Windows PowerShell/.NET Framework prerequisite already used.
        Add-Type -LiteralPath $source -ReferencedAssemblies 'System.Web.Extensions.dll' -OutputAssembly $exe -OutputType WindowsApplication
        $record = [ordered]@{ sourceSha256 = $SourceSha256; executableSha256 = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLowerInvariant() }
        Write-RuntimeJson (Join-Path $stage 'launcher.json') $record
        [IO.Directory]::Move($stage, $directory)
        $stage = $null
    }
    Write-Output (Join-Path $directory 'gormlin-launcher.exe')
} finally {
    # Preserve failed compiler output rather than deleting an uncertain stage.
    if ($stage) { Write-Warning "Launcher preparation failed; its exact stage is retained: $stage" }
    $owner.Dispose()
}
