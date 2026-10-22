@echo off
setlocal
rem First launch copies the old run-script profile into the standard data root.
rem The old profile is preserved; later launches recover the same published copy.
set "GORMLIN_LEGACY_ROOT=%~dp0.tmp\cef-shell-ui-r99"
set "GORMLIN_DATA_ROOT=%LOCALAPPDATA%\Gormlin"
if not defined LOCALAPPDATA set "GORMLIN_DATA_ROOT=%USERPROFILE%\AppData\Local\Gormlin"
set "GORMLIN_OPERATOR_EXE=%~dp0dist\gormlin.exe"
if not exist "%GORMLIN_OPERATOR_EXE%" (
  echo Gormlin build is missing: %GORMLIN_OPERATOR_EXE%
  exit /b 1
)
if exist "%GORMLIN_LEGACY_ROOT%\" (
  "%GORMLIN_OPERATOR_EXE%" --data-root "%GORMLIN_DATA_ROOT%" --adopt-profile-from "%GORMLIN_LEGACY_ROOT%" %*
) else (
  "%GORMLIN_OPERATOR_EXE%" --data-root "%GORMLIN_DATA_ROOT%" %*
)
exit /b %ERRORLEVEL%
