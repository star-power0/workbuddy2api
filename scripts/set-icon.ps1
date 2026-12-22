# set-icon.ps1 - one-shot: point the desktop shortcut icon at the project
# icon.ico and refresh the icon cache so it shows without re-login.
# Keep this file ASCII only - PS 5.1 reads no-BOM files as ANSI.
$ws = New-Object -ComObject WScript.Shell
$desktop = [Environment]::GetFolderPath('Desktop')
$lnk = $ws.CreateShortcut("$desktop\WorkBuddy Proxy.lnk")
$lnk.IconLocation = 'A:\ClaudeWorkspace\workbuddy2api\assets\icon.ico,0'
$lnk.Save()
ie4uinit.exe -show
Write-Output "ICON UPDATED: $($lnk.IconLocation)"
