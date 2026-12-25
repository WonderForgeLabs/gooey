# windows-sixel.ps1 -Kit DIR -Evidence DIR: opens the pictures page in
# Windows Terminal, which draws sixel, and keeps a picture of it. It fails
# when the page's sky has few colors: half blocks have one or two in a cell.
param(
  [Parameter(Mandatory)][string]$Kit,
  [Parameter(Mandatory)][string]$Evidence
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing, System.Windows.Forms
New-Item -ItemType Directory -Force $Evidence | Out-Null
$log = Join-Path $Evidence 'log.txt'
function Say([string]$t) { Write-Host $t; Add-Content -Path $log -Value $t -Encoding utf8 }
$at = Join-Path $env:RUNNER_TEMP 'wt'
gh release download --repo microsoft/terminal --pattern 'Microsoft.WindowsTerminal_*_x64.zip' --dir $at
if ($LASTEXITCODE) { exit $LASTEXITCODE }
Expand-Archive (Get-ChildItem $at -Filter *.zip | Select-Object -First 1).FullName $at
$wt = (Get-ChildItem $at -Recurse -Filter WindowsTerminal.exe | Select-Object -First 1)
Say "Windows Terminal $($wt.VersionInfo.ProductVersion) $($wt.Directory.Name)"
New-Item -ItemType File -Force (Join-Path $wt.DirectoryName '.portable') | Out-Null
$failed = 0
foreach ($page in 'pictures', 'colors', 'stocks') {
  $term = Start-Process $wt.FullName -PassThru -ArgumentList '--maximized', "`"$Kit\gooey.exe`"", '--engine', 'console', '--allow', 'gooey.dev/packs/net=net:https://api.coingecko.com', "`"$Kit\$page.gooey`""
  Start-Sleep -Seconds 15
  if ($page -eq 'stocks') { # the first button has the focus: Get prices
    [System.Windows.Forms.SendKeys]::SendWait('{ENTER}')
    Start-Sleep -Seconds 10
  }
  $b = [System.Windows.Forms.SystemInformation]::VirtualScreen
  $bmp = New-Object System.Drawing.Bitmap $b.Width, $b.Height
  $g = [System.Drawing.Graphics]::FromImage($bmp)
  $g.CopyFromScreen($b.Location, [System.Drawing.Point]::Empty, $b.Size)
  $bmp.Save((Join-Path $Evidence "$page.png"), [System.Drawing.Imaging.ImageFormat]::Png)
  if ($page -eq 'pictures') {
    # Down one column of pixels through the harbor.
    $seen = New-Object System.Collections.Generic.HashSet[int]
    for ($y = 0; $y -lt [Math]::Min(460, $b.Height); $y++) { [void]$seen.Add($bmp.GetPixel(100, $y).ToArgb()) }
    Say "$($seen.Count) colors down one column"
    if ($seen.Count -lt 60) { $failed++; Say 'FAIL  the picture is drawn in pixels' } else { Say 'PASS  the picture is drawn in pixels' }
  }
  $g.Dispose(); $bmp.Dispose()
  Get-Process gooey -ErrorAction SilentlyContinue | Stop-Process -Force
  Stop-Process -Id $term.Id -Force -ErrorAction SilentlyContinue
  Start-Sleep -Seconds 2
}
exit $failed
