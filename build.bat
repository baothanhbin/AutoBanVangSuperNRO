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

echo === [1/4] Publish .NET 10 Win32 Client (game\NroClient250.exe) + Selftest ===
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

echo === [2/4] Chay Go Unit Tests (%GO_BIN%) ===
"%GO_BIN%" vet ./...
if errorlevel 1 exit /b 1
"%GO_BIN%" test -count=1 ./...
if errorlevel 1 exit /b 1

echo === [3/4] Build Go backend (AutoBanVangRada12Core.exe) ===
if exist "%USERPROFILE%\go\bin\go-winres.exe" (
    "%USERPROFILE%\go\bin\go-winres.exe" make --in "winres\winres.json" --arch amd64
)
set "CGO_ENABLED=0"
"%GO_BIN%" build -trimpath -ldflags="-H windowsgui -s -w" -o "AutoBanVangRada12Core.exe" .
if errorlevel 1 exit /b 1

echo === [4/4] Build Rust desktop UI (AutoBanVangRada12.exe) ===
set "CARGO_BIN=%USERPROFILE%\.cargo\bin\cargo.exe"
if not exist "%CARGO_BIN%" (echo [ERROR] Thieu Rust Cargo & exit /b 1)
if not exist "C:\msys64\mingw64\bin\gcc.exe" (echo [ERROR] Thieu MSYS2 MinGW64 GCC & exit /b 1)
set "PATH=C:\msys64\mingw64\bin;%USERPROFILE%\.cargo\bin;%PATH%"
set "RUSTUP_TOOLCHAIN=stable-x86_64-pc-windows-gnu"
"%CARGO_BIN%" build --release --target x86_64-pc-windows-gnu --manifest-path "desktop-rs\Cargo.toml"
if errorlevel 1 exit /b 1
copy /Y "desktop-rs\target\x86_64-pc-windows-gnu\release\auto-ban-vang-rada12-ui.exe" "AutoBanVangRada12.exe" >nul
if errorlevel 1 exit /b 1

echo === BUILD ALL 4/4 OK! ===
exit /b 0
