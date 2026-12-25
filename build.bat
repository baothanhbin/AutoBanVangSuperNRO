@echo off
chcp 65001 >nul
setlocal
cd /d "%~dp0"

set "GO_BIN=%USERPROFILE%\sdk\go1.20.14\bin\go.exe"
if not exist "%GO_BIN%" (
    set "GO_BIN=C:\Program Files\Go\bin\go.exe"
)
if not exist "%GO_BIN%" (echo [ERROR] Thieu Go SDK & exit /b 1)
set "PATH=C:\Program Files\dotnet;C:\Program Files\Go\bin;%PATH%"

echo === [1/3] Publish .NET 10 Win32 Client (game\NroClient250.exe) + Selftest ===
if not exist "game" mkdir "game"
if not exist "game\assets\files" (
    echo [ERROR] Thieu thu muc game\assets\files!
    exit /b 1
)
dotnet publish "client\src\NroClientBase.csproj" -c Release -r win-x64 --self-contained true ^
  -p:PublishAot=false -p:PublishSingleFile=true -p:PublishTrimmed=true ^
  -p:IncludeNativeLibrariesForSelfExtract=true -p:EnableCompressionInSingleFile=true ^
  -p:DebugType=none -p:DebugSymbols=false -o "game" -v minimal
if errorlevel 1 exit /b 1

"game\NroClient250.exe" --selftest
if errorlevel 1 exit /b 1

echo === [2/3] Chay Go Unit Tests (%GO_BIN%) ===
"%GO_BIN%" vet ./...
if errorlevel 1 exit /b 1
"%GO_BIN%" test -count=1 ./...
if errorlevel 1 exit /b 1

echo === [3/3] Build Go QLTK (AutoBanVangRada12.exe) ===
if exist "%USERPROFILE%\go\bin\go-winres.exe" (
    "%USERPROFILE%\go\bin\go-winres.exe" make --in "winres\winres.json" --arch amd64
)
set "CGO_ENABLED=0"
"%GO_BIN%" build -trimpath -ldflags="-H windowsgui -s -w" -o "AutoBanVangRada12.exe" .
if errorlevel 1 exit /b 1

echo === BUILD ALL 3/3 OK! ===
exit /b 0
