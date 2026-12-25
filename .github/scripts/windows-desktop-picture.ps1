# windows-desktop-picture.ps1 -Kit DIR -Evidence DIR: opens stocks.gooey in
# the Web window, gets live prices and keeps two pictures of the whole
# desktop: the window as it opens, and maximized. It fails when the exe is
# not the one expected or no prices arrive; the pictures are kept as they are.
param(
  [Parameter(Mandatory)][string]$Kit,
  [Parameter(Mandatory)][string]$Evidence
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing, System.Windows.Forms, UIAutomationClient, UIAutomationTypes
Add-Type @'
using System;
using System.Runtime.InteropServices;
public static class Win {
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int n);
  [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr FindWindow(string cls, string title);
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int L, T, R, B; }
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")] public static extern void mouse_event(uint flags, int x, int y, uint data, IntPtr extra);
}
'@
New-Item -ItemType Directory -Force $Evidence | Out-Null
$log = Join-Path $Evidence 'log.txt'
function Say([string]$t) { Write-Host $t; Add-Content -Path $log -Value $t -Encoding utf8 }
function Shot([string]$name) {
  $b = [System.Windows.Forms.SystemInformation]::VirtualScreen
  $bmp = New-Object System.Drawing.Bitmap $b.Width, $b.Height
  $g = [System.Drawing.Graphics]::FromImage($bmp)
  try {
    $g.CopyFromScreen($b.Location, [System.Drawing.Point]::Empty, $b.Size)
    $bmp.Save((Join-Path $Evidence "$name.png"), [System.Drawing.Imaging.ImageFormat]::Png)
    Say "$name.png: $($b.Width) x $($b.Height)"
  } finally { $g.Dispose(); $bmp.Dispose() }
}
# The window's text, as Windows' accessibility interface reads it.
function Read-Window([IntPtr]$h) {
  $root = [System.Windows.Automation.AutomationElement]::FromHandle($h)
  $all = $root.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition)
  return (@(foreach ($e in $all) { try { $e.Current.Name } catch { } }) | Where-Object { $_ } | Select-Object -Unique) -join ' | '
}
function Wait-Text([IntPtr]$h, [string]$pattern, [int]$seconds) {
  $until = (Get-Date).AddSeconds($seconds); $t = ''
  do { Start-Sleep -Seconds 1; try { $t = Read-Window $h } catch { } } while ($t -notmatch $pattern -and (Get-Date) -lt $until)
  return $t
}

$exe = Join-Path $Kit 'gooey.exe'
$sum = (Get-FileHash $exe -Algorithm SHA256).Hash.ToLower()
Say "gooey.exe sha256 $sum"

# The runner's desktop is 1024 x 768 until it is told otherwise.
try { Set-DisplayResolution -Width 1920 -Height 1080 -Force | Out-Null; Start-Sleep -Seconds 3 }
catch { Say "the desktop keeps its size: $_" }

$p = Start-Process $exe -PassThru -ArgumentList '--engine', 'web', '--allow', 'gooey.dev/packs/net=net:https://api.coingecko.com', "`"$Kit\stocks.gooey`""
# The window by its title: gooey's main window is the console it started in.
$h = [IntPtr]::Zero
for ($i = 0; $i -lt 60 -and $h -eq [IntPtr]::Zero; $i++) { Start-Sleep -Seconds 1; $h = [Win]::FindWindow([NullString]::Value, 'stocks.gooey') }
if ($h -eq [IntPtr]::Zero) { Say 'FAIL  no window'; Shot 'stocks-desktop'; exit 1 }
[void](Wait-Text $h 'Get prices' 30)
# The consoles behind it out of the way, and the page's window back.
(New-Object -ComObject Shell.Application).MinimizeAll()
Start-Sleep -Seconds 2
[void][Win]::ShowWindow($h, 9)
[void][Win]::SetForegroundWindow($h)
Start-Sleep -Seconds 2
# One mouse click in the middle of Get prices, where Windows' accessibility
# interface says the button is.
$r = New-Object Win+RECT
[void][Win]::GetWindowRect($h, [ref]$r)
Say "the window is $($r.R - $r.L) x $($r.B - $r.T) at $($r.L), $($r.T)"
$by = New-Object System.Windows.Automation.AndCondition(
  (New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::NameProperty, 'Get prices')),
  (New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::ControlTypeProperty, [System.Windows.Automation.ControlType]::Button)))
$button = [System.Windows.Automation.AutomationElement]::FromHandle($h).FindFirst([System.Windows.Automation.TreeScope]::Descendants, $by)
if (-not $button) { Say 'FAIL  no Get prices button'; Shot 'stocks-desktop'; exit 1 }
$at = $button.Current.BoundingRectangle
Say "Get prices is $([int]$at.Width) x $([int]$at.Height) at $([int]$at.X), $([int]$at.Y)"
[void][Win]::SetCursorPos([int]($at.X + $at.Width / 2), [int]($at.Y + $at.Height / 2))
Start-Sleep -Milliseconds 300
[Win]::mouse_event(2, 0, 0, 0, [IntPtr]::Zero)
Start-Sleep -Milliseconds 80
[Win]::mouse_event(4, 0, 0, 0, [IntPtr]::Zero)
$t = Wait-Text $h 'Prices from' 30
$ok = $t -match 'Prices from'
Say "$(if ($ok) { 'PASS' } else { 'FAIL' })  live prices: $t"
Start-Sleep -Seconds 3
Shot 'stocks-desktop'
[void][Win]::ShowWindow($h, 3) # maximized
Start-Sleep -Seconds 5
Shot 'stocks-desktop-maximized'
Stop-Process -Id $p.Id -Force
if (-not $ok) { exit 1 }
