$ErrorActionPreference = 'Stop'
Uninstall-BinFile -Name 'gormlin'
$shortcut = Join-Path ([Environment]::GetFolderPath('CommonPrograms')) 'Gormlin.lnk'
if (Test-Path -LiteralPath $shortcut -PathType Leaf) {
    Remove-Item -LiteralPath $shortcut -Force
    Write-Host "Removed Start menu entry: $shortcut"
}
if ($env:ChocolateyToolsLocation) { $toolsRoot = $env:ChocolateyToolsLocation }
elseif ($env:ChocolateyInstall) { $toolsRoot = Join-Path $env:ChocolateyInstall 'tools' }
else { Write-Warning 'Chocolatey tools location is unavailable; preserving Gormlin runtime.'; return }
$runtimeRoot = Join-Path $toolsRoot 'GormlinRuntime'
$running = @(Get-Process -Name 'gormlin' -ErrorAction SilentlyContinue)
if ($running.Count -gt 0) {
    Write-Warning "Gormlin is still running; launcher was removed and runtime files are retained at $runtimeRoot."
    return
}
Remove-Item -LiteralPath $runtimeRoot -Recurse -Force
Write-Host 'Removed Chocolatey-managed Gormlin binaries; %LOCALAPPDATA%\Gormlin was preserved.'
