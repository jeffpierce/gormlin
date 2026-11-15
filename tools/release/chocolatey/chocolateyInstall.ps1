$ErrorActionPreference = 'Stop'
$metaPath = Join-Path $PSScriptRoot 'gormlin-package.json'
$meta = Get-Content -LiteralPath $metaPath -Raw | ConvertFrom-Json
if ($env:ChocolateyToolsLocation) { $toolsRoot = $env:ChocolateyToolsLocation }
elseif ($env:ChocolateyInstall) { $toolsRoot = Join-Path $env:ChocolateyInstall 'tools' }
else { throw 'Chocolatey tools location is unavailable.' }
$runtimeRoot = Join-Path $toolsRoot 'GormlinRuntime'
$powershell = Join-Path ([Environment]::GetFolderPath('System')) 'WindowsPowerShell\v1.0\powershell.exe'
$global:LASTEXITCODE = $null
& $powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File (Join-Path $PSScriptRoot 'build-launcher.ps1') `
    -SourceSha256 $meta.launcherSourceSha256 | Write-Output
if ($null -eq $global:LASTEXITCODE -or $global:LASTEXITCODE -ne 0) { throw "Gormlin windowed launcher preparation failed: $global:LASTEXITCODE" }
$windowed = Join-Path (Join-Path $PSScriptRoot "launcher-$($meta.launcherSourceSha256)") 'gormlin-launcher.exe'
if (-not (Test-Path -LiteralPath $windowed -PathType Leaf)) { throw 'The prepared Gormlin windowed launcher is missing.' }
$helper = Join-Path $PSScriptRoot 'windows-stage-update.ps1'
$global:LASTEXITCODE = $null
& $powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $helper `
    -RuntimeRoot $runtimeRoot -Version $meta.version -BuildVersion $meta.buildVersion `
    -ArtifactUrl $meta.artifactUrl -Sha256 $meta.sha256
if ($null -eq $global:LASTEXITCODE -or $global:LASTEXITCODE -ne 0) { throw "Gormlin runtime operation failed or needs completion: $global:LASTEXITCODE. See the selected-version receipt above before retrying." }
$launcher = Join-Path $PSScriptRoot 'gormlin.cmd'
Install-BinFile -Name 'gormlin' -Path $launcher
# Both terminal and Start menu launchers resolve the same atomic current.json.
# The graphical-subsystem launcher avoids a PowerShell/cmd console flash.
$exe = Join-Path (Join-Path (Join-Path $runtimeRoot 'versions') $meta.version) 'gormlin.exe'
$shortcut = Join-Path ([Environment]::GetFolderPath('CommonPrograms')) 'Gormlin.lnk'
Install-ChocolateyShortcut -ShortcutFilePath $shortcut -TargetPath $windowed -Arguments "`"$runtimeRoot`"" `
    -WorkingDirectory $runtimeRoot -Description 'Gormlin' -IconLocation $exe
Write-Host "Start menu entry: $shortcut -> current.json via windowed launcher"
Write-Host "Gormlin $($meta.version) installed at $runtimeRoot; user data remains in %LOCALAPPDATA%\Gormlin."
