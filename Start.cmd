@echo off
setlocal DisableDelayedExpansion
chcp 65001 >nul
if not exist "%~dp0runtime\python.exe" (
    echo Download and extract the Windows portable release to run this file.
    pause
    exit /b 1
)
"%~dp0runtime\python.exe" -X utf8 "%~dp0install.py" %*
set "EXIT_CODE=%ERRORLEVEL%"
echo.
pause
exit /b %EXIT_CODE%
