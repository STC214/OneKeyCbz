@echo off
setlocal enabledelayedexpansion

set "ROOT=%~dp0"
cd /d "%ROOT%"

if exist "dist" (
  powershell -NoProfile -ExecutionPolicy Bypass -Command "Get-ChildItem -LiteralPath 'dist' -Force | Remove-Item -Recurse -Force"
  if errorlevel 1 exit /b 1
)

call build.bat
if errorlevel 1 exit /b 1

echo Release ready: dist\OneKeyCbz.exe
endlocal
