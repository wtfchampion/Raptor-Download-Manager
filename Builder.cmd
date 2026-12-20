@echo off
setlocal EnableExtensions DisableDelayedExpansion
title Raptor Download Manager - Windows Release Builder
pushd "%~dp0" || exit /b 1
echo Raptor Download Manager ^| Windows Release Builder
setlocal EnableDelayedExpansion
set "RAPTOR_VERSION_INPUT=!RAPTOR_BUILD_VERSION!"
if not defined RAPTOR_BUILD_VERSION set /p "RAPTOR_VERSION_INPUT=Release version [1.24.11]: "
if not defined RAPTOR_VERSION_INPUT set "RAPTOR_VERSION_INPUT=1.24.11"
if not defined RAPTOR_BUILD_ARCH set "RAPTOR_BUILD_ARCH=amd64"
powershell.exe -NoLogo -NoProfile -Command "if ($env:RAPTOR_VERSION_INPUT.Length -gt 80 -or $env:RAPTOR_VERSION_INPUT -cnotmatch '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?\z') { Write-Host 'Enter a version such as 1.0.0 or 1.0.1-beta.1.'; exit 1 }; if ($env:RAPTOR_BUILD_ARCH -cnotin @('amd64','arm64')) { Write-Host 'RAPTOR_BUILD_ARCH must be amd64 or arm64.'; exit 1 }"
if errorlevel 1 goto failed

set "RAPTOR_GO=go.exe"
if exist ".toolchain\go\bin\go.exe" set "RAPTOR_GO=%CD%\.toolchain\go\bin\go.exe"
"%RAPTOR_GO%" version >nul 2>&1
if errorlevel 1 (
    echo Install Go 1.23 or later from https://go.dev/dl/ and run Builder.cmd again.
    goto failed
)

set "GOTOOLCHAIN=local"
set "GOPROXY=https://proxy.golang.org"
set "GOSUMDB=sum.golang.org"
set "GOPRIVATE="
set "GONOPROXY="
set "GONOSUMDB="
set "GOFLAGS="
set "GOOS=windows"
for /f "delims=" %%A in ('"%RAPTOR_GO%" env GOHOSTARCH') do set "GOARCH=%%A"
set "CGO_ENABLED=0"
set "RAPTOR_OUTPUT=dist\Raptor-Download-Manager-%RAPTOR_VERSION_INPUT%-windows-%RAPTOR_BUILD_ARCH%.exe"
echo Checking dependency integrity...
"%RAPTOR_GO%" mod verify
if errorlevel 1 goto failed
if not exist .raptor-build mkdir .raptor-build
echo Preparing application icon...
powershell.exe -NoLogo -NoProfile -ExecutionPolicy Bypass -File "%CD%\tools\make-icon.ps1" -Source "%CD%\logo.png" -Destination "%CD%\.raptor-build\logo.ico" -Preview "%CD%\ui\logo.png"
if errorlevel 1 goto failed
powershell.exe -NoLogo -NoProfile -ExecutionPolicy Bypass -File "%CD%\tools\package-extensions.ps1"
if errorlevel 1 goto failed
"%RAPTOR_GO%" run github.com/akavel/rsrc@v0.10.2 -ico .raptor-build\logo.ico -arch %RAPTOR_BUILD_ARCH% -o raptor_icon_windows_%RAPTOR_BUILD_ARCH%.syso
if errorlevel 1 goto failed
set "GOARCH=%RAPTOR_BUILD_ARCH%"
if not exist dist mkdir dist
echo Building Raptor Download Manager %RAPTOR_VERSION_INPUT% for Windows %RAPTOR_BUILD_ARCH%...
"%RAPTOR_GO%" build -mod=readonly -trimpath -buildvcs=false -ldflags "-H=windowsgui -s -w -X main.version=%RAPTOR_VERSION_INPUT%" -o "%RAPTOR_OUTPUT%" .
if errorlevel 1 goto failed
powershell.exe -NoLogo -NoProfile -Command "$ErrorActionPreference='Stop'; $hash=(Get-FileHash -LiteralPath $env:RAPTOR_OUTPUT -Algorithm SHA256).Hash.ToLowerInvariant(); ($hash+'  '+(Split-Path -Leaf $env:RAPTOR_OUTPUT)) | Set-Content -LiteralPath ($env:RAPTOR_OUTPUT+'.sha256') -Encoding ASCII; Write-Host ('SHA-256: '+$hash)"
if errorlevel 1 goto failed
echo Built: %RAPTOR_OUTPUT%
popd
if not defined RAPTOR_BUILD_VERSION pause
exit /b 0

:failed
echo Raptor Download Manager build failed.
popd
if not defined RAPTOR_BUILD_VERSION pause
exit /b 1
