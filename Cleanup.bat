@echo off
setlocal
if /i "%~1"=="--preview" (
    powershell.exe -NoLogo -NoProfile -ExecutionPolicy Bypass -File "%~dp0tools\clean-build.ps1" -WhatIf
    exit /b
)
powershell.exe -NoLogo -NoProfile -ExecutionPolicy Bypass -File "%~dp0tools\clean-build.ps1"
set "CLEAN_EXIT=%ERRORLEVEL%"
pause
exit /b %CLEAN_EXIT%
