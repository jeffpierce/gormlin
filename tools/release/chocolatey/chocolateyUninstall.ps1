$ErrorActionPreference = 'Stop'
Uninstall-BinFile -Name 'gormlin'
if ($env:ChocolateyToolsLocation) { $toolsRoot = $env:ChocolateyToolsLocation }
elseif ($env:ChocolateyInstall) { $toolsRoot = Join-Path $env:ChocolateyInstall 'tools' }
else { Write-Warning 'Chocolatey tools location is unavailable; preserving Gormlin runtime.'; return }
$runtimeRoot = Join-Path $toolsRoot 'GormlinRuntime'
$ownerPath = Join-Path $runtimeRoot 'runtime-owner.json'
if (-not (Test-Path -LiteralPath $ownerPath -PathType Leaf)) {
    Write-Warning "Gormlin runtime ownership marker missing; preserving $runtimeRoot."
    return
}
$owner = Get-Content -LiteralPath $ownerPath -Raw | ConvertFrom-Json
if ($owner.application -ne 'gormlin' -or [IO.Path]::GetFileName($runtimeRoot) -ne 'GormlinRuntime') {
    throw "Refusing to remove unowned runtime path: $runtimeRoot"
}
$runtimeItem = Get-Item -LiteralPath $runtimeRoot -Force
if (($runtimeItem.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) {
    throw "Refusing to recursively remove linked runtime path: $runtimeRoot"
}
$running = @(Get-Process -Name 'gormlin' -ErrorAction SilentlyContinue)
if ($running.Count -gt 0) {
    Write-Warning "Gormlin is still running; launcher was removed and runtime files are retained at $runtimeRoot."
    return
}
Remove-Item -LiteralPath $runtimeRoot -Recurse -Force
Write-Host 'Removed Chocolatey-managed Gormlin binaries; %LOCALAPPDATA%\Gormlin was preserved.'
