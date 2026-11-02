@echo off
setlocal
set "TOOLS=%ChocolateyToolsLocation%"
if not defined TOOLS set "TOOLS=%ChocolateyInstall%\tools"
if not defined ChocolateyInstall if not defined ChocolateyToolsLocation (
  echo Chocolatey tools location is unavailable. 1>&2
  exit /b 1
)
set "ROOT=%TOOLS%\GormlinRuntime"
set "GORMLIN_CURRENT=%ROOT%\current.json"
for /f "usebackq delims=" %%V in (`powershell.exe -NoProfile -Command "$p=Get-Content -Raw -LiteralPath $env:GORMLIN_CURRENT ^| ConvertFrom-Json; $p.version"`) do set "VERSION=%%V"
if not defined VERSION (
  echo Gormlin runtime is not installed. 1>&2
  exit /b 1
)
"%ROOT%\versions\%VERSION%\gormlin.exe" %*
exit /b %ERRORLEVEL%
