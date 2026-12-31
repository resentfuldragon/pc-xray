# Tries the Windows installer the way a person would use it, but silently:
# install, check the files, shortcuts and the entry in Settings > Apps, start the app
# in its headless mode and talk to it, then uninstall and check everything is gone.
# Runs once for an install for everyone (/ALLUSERS) and once for the current user.
# Usage: smoke-test.ps1 -Setup dist\PCXRay-Setup-Windows-x64.exe -Version 1.2.0
param(
  [Parameter(Mandatory)] [string] $Setup,
  [Parameter(Mandatory)] [string] $Version
)
$ErrorActionPreference = 'Stop'
$appId = '{8AB0BA0D-02DE-4D54-877D-B14D8303D8ED}_is1'
$exeName = 'PC X-Ray.exe'

function Check($ok, $what) {
  if (-not $ok) { throw "FAILED: $what" }
  Write-Host "ok: $what"
}

function Wait-Until([scriptblock] $cond, [int] $seconds = 60) {
  for ($i = 0; $i -lt $seconds * 2; $i++) {
    if (& $cond) { return $true }
    Start-Sleep -Milliseconds 500
  }
  return $false
}

function Test-Engine($exe, $port) {
  $out = Join-Path $env:RUNNER_TEMP "serve-$port.txt"
  $p = Start-Process -FilePath $exe -ArgumentList '-serve', "127.0.0.1:$port" -RedirectStandardOutput $out -PassThru
  try {
    $got = Wait-Until { (Test-Path $out) -and ((Get-Content $out -Raw) -match 'http://') } 30
    Check $got "the app started and printed its start link"
    $url = ((Get-Content $out) | Where-Object { $_ -like 'http://*' } | Select-Object -First 1).Trim()
    $page = Invoke-WebRequest -UseBasicParsing $url
    Check ($page.Content -match '<title>PC X-Ray</title>') "the app serves its page"
    $ticket = $url.Substring($url.IndexOf('t=') + 2)
    $key = (Invoke-RestMethod -Method Post -Uri "http://127.0.0.1:$port/api/open" -Headers @{ 'X-Ticket' = $ticket }).key
    Check ($key) "the start link trades for a key"
    $start = Invoke-RestMethod -Uri "http://127.0.0.1:$port/api/start" -Headers @{ 'X-Key' = $key }
    Check ($start.version -eq $Version -and $start.os -eq 'windows') "the app reports version $($start.version) on $($start.os)"
  } finally {
    Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
    Wait-Until { -not (Get-Process -Id $p.Id -ErrorAction SilentlyContinue) } 15 | Out-Null
  }
}

$modes = @(
  @{ Name = 'everyone'; Flag = '/ALLUSERS'; Reg = 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall';
     Menu = [Environment]::GetFolderPath('CommonPrograms'); Desktop = [Environment]::GetFolderPath('CommonDesktopDirectory'); Port = 47231 },
  @{ Name = 'current user'; Flag = '/CURRENTUSER'; Reg = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall';
     Menu = [Environment]::GetFolderPath('Programs'); Desktop = [Environment]::GetFolderPath('Desktop'); Port = 47232 }
)

foreach ($m in $modes) {
  Write-Host "--- install for $($m.Name)"
  $log = Join-Path $env:RUNNER_TEMP "install-$($m.Port).log"
  $p = Start-Process -FilePath $Setup -Wait -PassThru -ArgumentList `
    '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', $m.Flag, '/TASKS=desktopicon', "/LOG=`"$log`""
  if ($p.ExitCode -ne 0) { Get-Content $log | Select-Object -Last 40; throw "setup exited with $($p.ExitCode)" }

  $key = Join-Path $m.Reg $appId
  Check (Test-Path $key) "Settings > Apps has an entry ($key)"
  $entry = Get-ItemProperty $key
  Check ($entry.DisplayName -eq 'PC X-Ray') "its name is $($entry.DisplayName)"
  Check ($entry.DisplayVersion -eq $Version) "its version is $($entry.DisplayVersion)"
  Check ($entry.DisplayIcon -like "*$exeName") "it shows the app's icon ($($entry.DisplayIcon))"
  $dir = $entry.InstallLocation.TrimEnd('\')
  $uninstaller = $entry.UninstallString.Trim('"')
  Check (Test-Path $uninstaller) "the uninstaller is there ($uninstaller)"
  foreach ($f in $exeName, 'LICENSE.txt', 'THIRD-PARTY-LICENSES.txt') {
    Check (Test-Path (Join-Path $dir $f)) "installed $dir\$f"
  }
  $menuLink = Join-Path $m.Menu 'PC X-Ray.lnk'
  $deskLink = Join-Path $m.Desktop 'PC X-Ray.lnk'
  Check (Test-Path $menuLink) "Start menu shortcut ($menuLink)"
  Check (Test-Path $deskLink) "desktop shortcut ($deskLink)"
  $target = (New-Object -ComObject WScript.Shell).CreateShortcut($menuLink).TargetPath
  Check ($target -eq (Join-Path $dir $exeName)) "the shortcut opens $target"

  Test-Engine (Join-Path $dir $exeName) $m.Port

  Write-Host "--- uninstall for $($m.Name)"
  Start-Process -FilePath $uninstaller -Wait -ArgumentList '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART'
  # The uninstaller hands over to a copy of itself, so wait for the work to finish.
  Check (Wait-Until { -not (Test-Path $key) -and -not (Test-Path (Join-Path $dir $exeName)) }) "uninstall removed the app and its entry"
  Check (-not (Test-Path $menuLink) -and -not (Test-Path $deskLink)) "uninstall removed the shortcuts"
}
Write-Host "All installer checks passed."
