@echo off
setlocal DisableDelayedExpansion
set "TOOLS=%ChocolateyToolsLocation%"
if not defined TOOLS set "TOOLS=%ChocolateyInstall%\tools"
if not defined ChocolateyInstall if not defined ChocolateyToolsLocation (
  echo Chocolatey tools location is unavailable. 1>&2
  exit /b 1
)
set "ROOT=%TOOLS%\GormlinRuntime"
set "LAUNCHER=%~dp0launcher-@@LAUNCHER_SHA256@@\gormlin-launcher.exe"
if not exist "%LAUNCHER%" (
  echo Gormlin runtime launcher is missing. Reinstall the Chocolatey package. 1>&2
  exit /b 1
)
"%LAUNCHER%" "%ROOT%" --terminal %*
exit /b %ERRORLEVEL%
