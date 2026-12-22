' launch.vbs - WorkBuddy Proxy one-click launcher (desktop shortcut target).
' Runs silently with no console window: if the service is not running, it
' starts the hidden watchdog and waits for health (about 3-15s); if already
' running, it opens instantly. Then it opens the admin page in a Chrome app
' window (--app, no address bar); falls back to the default browser without
' Chrome. Keep this file ASCII only - wscript reads no-BOM files as ANSI.
Option Explicit
Const HEALTH = "http://127.0.0.1:8091/healthz"
Const ADMIN  = "http://127.0.0.1:8091/admin"
Const BASE   = "A:\ClaudeWorkspace\workbuddy2api"

Dim sh, fso, chrome, i, ok
Set sh = CreateObject("WScript.Shell")
Set fso = CreateObject("Scripting.FileSystemObject")

' Locate Chrome (same probe order as start-workbuddy.cmd).
chrome = ""
If fso.FileExists(sh.ExpandEnvironmentStrings("%ProgramFiles%\Google\Chrome\Application\chrome.exe")) Then
  chrome = sh.ExpandEnvironmentStrings("%ProgramFiles%\Google\Chrome\Application\chrome.exe")
ElseIf fso.FileExists(sh.ExpandEnvironmentStrings("%ProgramFiles(x86)%\Google\Chrome\Application\chrome.exe")) Then
  chrome = sh.ExpandEnvironmentStrings("%ProgramFiles(x86)%\Google\Chrome\Application\chrome.exe")
ElseIf fso.FileExists(sh.ExpandEnvironmentStrings("%LocalAppData%\Google\Chrome\Application\chrome.exe")) Then
  chrome = sh.ExpandEnvironmentStrings("%LocalAppData%\Google\Chrome\Application\chrome.exe")
End If

' Healthy = system curl answers healthz (any HTTP answer counts as alive,
' same as start-workbuddy.cmd).
Function Healthy()
  Healthy = (sh.Run("%ComSpec% /c ""C:\Windows\System32\curl.exe"" -s -o NUL -m 3 " & HEALTH, 0, True) = 0)
End Function

If Not Healthy() Then
  ' Not running: start the hidden watchdog (watchdog.vbs is windowless),
  ' then poll health for up to 15 seconds.
  sh.CurrentDirectory = BASE
  sh.Run "wscript.exe """ & BASE & "\watchdog.vbs""", 0, False
  ok = False
  For i = 1 To 15
    WScript.Sleep 1000
    If Healthy() Then
      ok = True
      Exit For
    End If
  Next
  If Not ok Then WScript.Quit 1
End If

' Chrome app window (frameless, desktop-app like).
' Isolated user-data-dir: never merges with the user's daily Chrome instance.
' --workbuddy-admin-window is a marker flag for stop-helper.ps1 to close this
' window at OS level when stopping the service (Chrome ignores unknown flags
' but keeps them on the command line, so process query can match it).
If chrome <> "" Then
  sh.Run """" & chrome & """ --user-data-dir=""" & BASE & "\data\admin-profile"" --workbuddy-admin-window --no-first-run --no-default-browser-check --app=" & ADMIN, 1, False
Else
  sh.Run "rundll32.exe url.dll,FileProtocolHandler " & ADMIN, 0, False
End If
