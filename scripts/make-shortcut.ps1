# make-shortcut.ps1 - one-shot: create the desktop shortcut for WorkBuddy Proxy.
# The shortcut points to launch.vbs, which starts the service if needed and
# opens the admin page in a Chrome app window (no console window).
# Keep this file ASCII only - PS 5.1 reads no-BOM files as ANSI.
$ws = New-Object -ComObject WScript.Shell
$desktop = [Environment]::GetFolderPath('Desktop')
$lnk = $ws.CreateShortcut("$desktop\WorkBuddy Proxy.lnk")
$lnk.TargetPath = 'A:\ClaudeWorkspace\workbuddy2api\launch.vbs'
$lnk.WorkingDirectory = 'A:\ClaudeWorkspace\workbuddy2api'
$chrome = "$env:ProgramFiles\Google\Chrome\Application\chrome.exe"
if (Test-Path $chrome) { $lnk.IconLocation = "$chrome,0" }
$lnk.Description = 'WorkBuddy Proxy admin console (auto-starts the service)'
$lnk.Save()
Write-Output "CREATED: $desktop\WorkBuddy Proxy.lnk"
