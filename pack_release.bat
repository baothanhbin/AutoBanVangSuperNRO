@echo off
chcp 65001 >nul
setlocal
cd /d "%~dp0"

set "PKG_NAME=ModX_HTeam_AutoGomVP_v100_Public"
set "STAGE=release\%PKG_NAME%"
set "ZIP=release\%PKG_NAME%.zip"

echo === [1/3] Kiem tra file build san sang ===
if not exist "AutoBanVangRada12.exe" (echo [ERROR] Thieu AutoBanVangRada12.exe & exit /b 1)
if not exist "AutoBanVangRada12Core.exe" (echo [ERROR] Thieu AutoBanVangRada12Core.exe & exit /b 1)
if not exist "game\NroClient250.exe" (echo [ERROR] Thieu game\NroClient250.exe & exit /b 1)
if not exist "game\assets\files" (echo [ERROR] Thieu game\assets\files & exit /b 1)

echo === [2/3] Gom ban sach vao %STAGE% (0 data / 0 vault / 0 rms) ===
if exist "%STAGE%" rmdir /s /q "%STAGE%"
if exist "%ZIP%" del /q "%ZIP%"
mkdir "%STAGE%\game"

copy /Y "AutoBanVangRada12.exe" "%STAGE%\" >nul
copy /Y "AutoBanVangRada12Core.exe" "%STAGE%\" >nul
copy /Y "README.md" "%STAGE%\" >nul
copy /Y "game\NroClient250.exe" "%STAGE%\game\" >nul
xcopy /E /I /Y /Q "game\assets" "%STAGE%\game\assets" >nul

echo === [3/3] Dong goi %ZIP% ===
powershell -NoProfile -Command "Compress-Archive -LiteralPath '%STAGE%' -DestinationPath '%ZIP%' -Force"
if errorlevel 1 exit /b 1

echo PACK RELEASE OK: %ZIP%
exit /b 0
