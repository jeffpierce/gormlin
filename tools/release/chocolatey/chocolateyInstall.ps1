$ErrorActionPreference = 'Stop'
$metaPath = Join-Path $PSScriptRoot 'gormlin-package.json'
$meta = Get-Content -LiteralPath $metaPath -Raw | ConvertFrom-Json
if ($env:ChocolateyToolsLocation) { $toolsRoot = $env:ChocolateyToolsLocation }
elseif ($env:ChocolateyInstall) { $toolsRoot = Join-Path $env:ChocolateyInstall 'tools' }
else { throw 'Chocolatey tools location is unavailable.' }
$runtimeRoot = Join-Path $toolsRoot 'GormlinRuntime'
$helper = Join-Path $PSScriptRoot 'windows-stage-update.ps1'
& powershell.exe -NoProfile -ExecutionPolicy Bypass -File $helper `
    -RuntimeRoot $runtimeRoot -Version $meta.version -BuildVersion $meta.buildVersion `
    -ArtifactUrl $meta.artifactUrl -Sha256 $meta.sha256
if ($LASTEXITCODE -ne 0) { throw "Gormlin runtime installation failed: $LASTEXITCODE" }
$launcher = Join-Path $PSScriptRoot 'gormlin.cmd'
Install-BinFile -Name 'gormlin' -Path $launcher
# The Start menu entry opens the window directly; gormlin.exe is a windowed
# program, so no console window comes with it. The command-line launcher above
# stays for terminal use.
$exe = Join-Path (Join-Path (Join-Path $runtimeRoot 'versions') $meta.version) 'gormlin.exe'
$shortcut = Join-Path ([Environment]::GetFolderPath('CommonPrograms')) 'Gormlin.lnk'
Install-ChocolateyShortcut -ShortcutFilePath $shortcut -TargetPath $exe `
    -WorkingDirectory (Split-Path -Parent $exe) -Description 'Gormlin' -IconLocation $exe
Write-Host "Start menu entry: $shortcut -> $exe"
Write-Host "Gormlin $($meta.version) installed at $runtimeRoot; user data remains in %LOCALAPPDATA%\Gormlin."
