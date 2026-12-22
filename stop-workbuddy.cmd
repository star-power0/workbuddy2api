@echo off
setlocal
title WorkBuddy Proxy - Stopping

echo ============================================================
echo   WorkBuddy Proxy - Stop
echo ============================================================
echo.

powershell -NoProfile -ExecutionPolicy Bypass -File "A:\ClaudeWorkspace\workbuddy2api\stop-helper.ps1"

echo.
echo Auto-close in 3s...
C:\Windows\System32\ping.exe -n 4 127.0.0.1 >nul
exit /b 0
