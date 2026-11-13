@echo off
setlocal
rem Starts this checkout's build with the same data root a double-click on
rem dist\gormlin.exe opens: --data-root when given, else the profile selector
rem file, else the standard data root. Every argument is passed along. Gormlin
rem is a windowed program; this script waits for it, its output appears in this
rem terminal, and the script returns its exit code.
set "GORMLIN_OPERATOR_EXE=%~dp0dist\gormlin.exe"
if not exist "%GORMLIN_OPERATOR_EXE%" (
  echo Gormlin build is missing: %GORMLIN_OPERATOR_EXE%
  exit /b 1
)
"%GORMLIN_OPERATOR_EXE%" %*
exit /b %ERRORLEVEL%
