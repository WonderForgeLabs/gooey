# windows-pages.ps1 -Exe GOOEY -Pages DIR -Evidence DIR: checks every page in
# DIR with `gooey --check`, then runs each in a console of its own, presses a
# few keys and keeps a picture of it.
param(
  [Parameter(Mandatory)][string]$Exe,
  [Parameter(Mandatory)][string]$Pages,
  [Parameter(Mandatory)][string]$Evidence
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing, System.Windows.Forms
New-Item -ItemType Directory -Force $Evidence | Out-Null
$log = Join-Path $Evidence 'log.txt'
$failed = 0
function Say([string]$t) { Write-Host $t; Add-Content -Path $log -Value $t -Encoding utf8 }
function Shot([string]$name) {
  $b = [System.Windows.Forms.SystemInformation]::VirtualScreen
  $bmp = New-Object System.Drawing.Bitmap $b.Width, $b.Height
  $g = [System.Drawing.Graphics]::FromImage($bmp)
  $g.CopyFromScreen($b.Location, [System.Drawing.Point]::Empty, $b.Size)
  $bmp.Save((Join-Path $Evidence "$name.png"), [System.Drawing.Imaging.ImageFormat]::Png)
  $g.Dispose(); $bmp.Dispose()
}
Say "gooey.exe sha256 $((Get-FileHash $Exe -Algorithm SHA256).Hash.ToLower())"
$keys = @{
  signup = @('Ada', '{TAB}', 'ada@example.org', '{TAB}{TAB}{TAB}{TAB}', 'ada')
  pizza  = @('{RIGHT}{TAB}{RIGHT}{RIGHT}{TAB}{TAB} {TAB}{TAB} {TAB} ')
  files  = @('{TAB}{TAB}{ENTER}')
  quest  = @('{TAB}{TAB} {TAB}{RIGHT}{TAB}{RIGHT}{RIGHT}')
  colors = @('{TAB}{RIGHT}{RIGHT}{RIGHT}{RIGHT}{RIGHT}{RIGHT}{RIGHT}{RIGHT}{RIGHT}')
}
foreach ($page in Get-ChildItem $Pages -Filter *.gooey) {
  $ErrorActionPreference = 'Continue'
  & $Exe --check $page.FullName
  $ok = $LASTEXITCODE -eq 0
  $ErrorActionPreference = 'Stop'
  if (-not $ok) { $failed++ }
  Say "$(if ($ok) { 'PASS' } else { 'FAIL' })  gooey --check $($page.Name)"
  Start-Process conhost.exe -ArgumentList "`"$Exe`" `"$($page.FullName)`""
  Start-Sleep -Seconds 12
  foreach ($k in $keys[$page.BaseName]) { [System.Windows.Forms.SendKeys]::SendWait($k); Start-Sleep -Milliseconds 700 }
  Start-Sleep -Seconds 1
  $up = $null -ne (Get-Process gooey -ErrorAction SilentlyContinue)
  if (-not $up) { $failed++ }
  Say "$(if ($up) { 'PASS' } else { 'FAIL' })  $($page.Name) runs in a console"
  Shot $page.BaseName
  Get-Process gooey -ErrorAction SilentlyContinue | Stop-Process -Force
  Start-Sleep -Seconds 1
}
if ($failed) { Say "$failed checks failed"; exit 1 }
Say 'every check passed'
exit 0
