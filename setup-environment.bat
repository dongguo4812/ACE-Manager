@echo off
setlocal
chcp 65001 >nul
title ACE Manager - Environment Setup

echo.
echo ==========================================
echo   ACE Manager - One-click Dev Setup
echo ==========================================
echo.
echo This will check and prepare the development
echo environment. Existing Go and Node.js installs
echo will be reused.
echo.

powershell.exe -NoLogo -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\setup.ps1" -Mode Setup
set "RESULT=%ERRORLEVEL%"

echo.
if not "%RESULT%"=="0" (
    echo [FAILED] Environment setup did not complete.
    echo Check the error messages above, then run this file again.
) else (
    echo [SUCCESS] Development environment is ready.
)
echo.
pause
exit /b %RESULT%
