# windows-ask.ps1 -Kit DIR -Evidence DIR: opens the two pages that ask for
# something as a double click does, with no --allow, and answers the question:
# no, yes, a second open, after `gooey settings --forget-access`, and after
# the page asks for something else; in the Web window, then in Console. It
# keeps a picture of each. For a throwaway CI machine: it registers gooey,
# changes console settings and the desktop's size, and presses keys.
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
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int L, T, R, B; }
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
}
'@
New-Item -ItemType Directory -Force $Evidence | Out-Null
$log = Join-Path $Evidence 'log.txt'
$failed = New-Object System.Collections.Generic.List[string]
$button = [System.Windows.Automation.ControlType]::Button
$radio = [System.Windows.Automation.ControlType]::RadioButton
$checkbox = [System.Windows.Automation.ControlType]::CheckBox

function Say([string]$text) { Write-Host $text; Add-Content -Path $log -Value $text -Encoding utf8 }
function Check([string]$what, [bool]$ok) {
  if ($ok) { Say "PASS  $what" } else { Say "FAIL  $what"; $failed.Add($what) }
}

# --- the Web window, through Windows' accessibility interface
function Window([int]$seconds) {
  $until = (Get-Date).AddSeconds($seconds)
  do {
    $p = Get-Process gooey -ErrorAction SilentlyContinue | Where-Object { $_.MainWindowHandle -ne 0 } | Select-Object -First 1
    if ($p) { return $p }
    Start-Sleep -Milliseconds 300
  } while ((Get-Date) -lt $until)
  return $null
}
function Elements($p) {
  $p.Refresh()
  $root = [System.Windows.Automation.AutomationElement]::FromHandle($p.MainWindowHandle)
  return $root.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition)
}
function Text($p) {
  $names = foreach ($e in Elements $p) { try { $e.Current.Name } catch { } }
  return (@($names | Where-Object { $_ } | Select-Object -Unique) -join ' | ')
}
function Wait-Text($p, [string]$pattern, [int]$seconds) {
  $until = (Get-Date).AddSeconds($seconds); $t = ''
  do {
    Start-Sleep -Milliseconds 500
    try { $t = Text $p } catch { }
  } while ($t -notmatch $pattern -and (Get-Date) -lt $until)
  return $t
}
function Element($p, [string]$pattern, $type) {
  foreach ($e in Elements $p) {
    try { if ($e.Current.Name -match $pattern -and $e.Current.ControlType -eq $type) { return $e } } catch { }
  }
  throw "nothing in the window is named $pattern"
}
function Press($p, [string]$pattern) {
  (Element $p $pattern $button).GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke()
}
function Front($p) {
  $p.Refresh()
  [void][Win]::ShowWindow($p.MainWindowHandle, 9)
  [void][Win]::SetForegroundWindow($p.MainWindowHandle)
  Start-Sleep -Seconds 1
}
function Shot($p, [string]$name) {
  Front $p
  $r = New-Object Win+RECT
  [void][Win]::GetWindowRect($p.MainWindowHandle, [ref]$r)
  $bmp = New-Object System.Drawing.Bitmap ($r.R - $r.L), ($r.B - $r.T)
  $g = [System.Drawing.Graphics]::FromImage($bmp)
  try {
    $g.CopyFromScreen($r.L, $r.T, 0, 0, $bmp.Size)
    $bmp.Save((Join-Path $Evidence "$name.png"), [System.Drawing.Imaging.ImageFormat]::Png)
    Say "saved $name.png"
  } finally { $g.Dispose(); $bmp.Dispose() }
}

# --- the console that a double click opens, through conio.exe
$conio = Join-Path $env:RUNNER_TEMP 'conio.exe'
function Shell-Id([int]$seconds) {
  $until = (Get-Date).AddSeconds($seconds)
  do {
    $c = Get-CimInstance Win32_Process -Filter "Name='cmd.exe'" | Where-Object { $_.CommandLine -match 'GOOEY_EXE' } | Select-Object -First 1
    if ($c) { return [int]$c.ProcessId }
    Start-Sleep -Milliseconds 300
  } while ((Get-Date) -lt $until)
  throw 'no console came up'
}
function Con-Text([int]$id) { return ((& $conio read $id) | Select-Object -Skip 1 | ForEach-Object { $_.TrimEnd() } | Where-Object { $_ }) -join "`n" }
function Con-Wait([int]$id, [string]$pattern, [int]$seconds) {
  $until = (Get-Date).AddSeconds($seconds); $t = ''
  do { Start-Sleep -Milliseconds 500; $t = Con-Text $id } while ($t -notmatch $pattern -and (Get-Date) -lt $until)
  return $t
}
function Con-Send([int]$id, [string]$keys) {
  $out = & $conio send $id (-join ($keys.ToCharArray() | ForEach-Object { '{0:x4}' -f [int]$_ }))
  if ($LASTEXITCODE) { throw $out }
}
function Con-Shot([int]$id, [string]$name) {
  $out = & $conio shot $id (Join-Path $Evidence "$name.png")
  if ($LASTEXITCODE) { throw $out }
  Say "saved $name.png"
}

# --- both
# explorer.exe FILE hands the file to the shell, which opens it with the
# handler registered for its type, as a double click does.
function Double-Click([string]$file) { Start-Process explorer.exe -ArgumentList "`"$file`"" }
function Close-All {
  Get-Process gooey -ErrorAction SilentlyContinue | Stop-Process -Force
  Get-CimInstance Win32_Process -Filter "Name='cmd.exe'" | Where-Object { $_.CommandLine -match 'GOOEY_EXE' } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
  Start-Sleep -Seconds 1
}
function Settings([string]$flag) {
  $psi = New-Object System.Diagnostics.ProcessStartInfo $exe
  $psi.Arguments = "settings $flag"
  $psi.UseShellExecute = $false
  $psi.RedirectStandardError = $true
  $p = [System.Diagnostics.Process]::Start($psi)
  $text = $p.StandardError.ReadToEnd().Trim()
  $p.WaitForExit()
  Check "gooey settings $flag exits 0 ($($p.ExitCode))$(if ($text) { ": $text" })" ($p.ExitCode -eq 0)
}
function Pick([string]$engine) {
  $p = Window 60
  if (-not $p) { throw 'no picker came up' }
  [void](Wait-Text $p 'Always use this' 60)
  (Element $p "^$engine" $radio).GetCurrentPattern([System.Windows.Automation.SelectionItemPattern]::Pattern).Select()
  (Element $p '^Always use this' $checkbox).GetCurrentPattern([System.Windows.Automation.TogglePattern]::Pattern).Toggle()
  Shot $p "picker-$($engine.ToLower())"
  Press $p '^Open$'
}
# Whether this machine looked up the prices' address since Forget-Lookups:
# a page that got nothing did not even ask where it is.
function Forget-Lookups { Clear-DnsClientCache }
function Looked-Up { return $null -ne (Get-DnsClientCache -ErrorAction SilentlyContinue | Where-Object { $_.Entry -match 'coingecko' }) }
function Answers { return @(Get-ChildItem (Join-Path $env:APPDATA 'gooey\access') -File -ErrorAction SilentlyContinue).Count }

$dir = Join-Path $env:LOCALAPPDATA 'Programs\gooey'
$docs = Join-Path $env:USERPROFILE 'Documents\Gooey pages'
New-Item -ItemType Directory -Force $dir, $docs | Out-Null
Copy-Item (Join-Path $Kit 'gooey.exe') $dir
Copy-Item (Join-Path $Kit '*.gooey'), (Join-Path $Kit '*.wasm'), (Join-Path $Kit 'notes.txt') $docs
$exe = Join-Path $dir 'gooey.exe'
$stocks = Join-Path $docs 'stocks.gooey'
$folder = Join-Path $docs 'folder.gooey'
$page = [System.IO.File]::ReadAllText($stocks)
$want = 'Access="net:https://api.coingecko.com"'
$other = 'Access="net:https://api.coingecko.com,https://www.coingecko.com"'
if (-not $page.Contains($want)) { throw "stocks.gooey does not hold $want" }
Say "gooey.exe sha256 $((Get-FileHash $exe -Algorithm SHA256).Hash.ToLower())"

try { Set-DisplayResolution -Width 1920 -Height 1080 -Force | Out-Null; Start-Sleep -Seconds 3 } catch { Say "the desktop keeps its size: $_" }
# Consoles in conhost, whose window can be read, and large enough.
$conhost = '{B23D10C0-E52E-411E-9D5B-C09FDF709C7D}'
New-Item -Force 'HKCU:\Console\%%Startup' | Out-Null
foreach ($n in 'DelegationConsole', 'DelegationTerminal') { New-ItemProperty -Force 'HKCU:\Console\%%Startup' -Name $n -Value $conhost | Out-Null }
foreach ($n in 'WindowSize', 'ScreenBufferSize') { New-ItemProperty -Force HKCU:\Console -Name $n -PropertyType DWord -Value (42 * 65536 + 124) | Out-Null }
New-ItemProperty -Force HKCU:\Console -Name FaceName -Value Consolas | Out-Null
New-ItemProperty -Force HKCU:\Console -Name FontSize -PropertyType DWord -Value (16 * 65536) | Out-Null
& "$env:SystemRoot\Microsoft.NET\Framework64\v4.0.30319\csc.exe" /nologo /r:System.Drawing.dll "/out:$conio" (Join-Path $PSScriptRoot 'parity\conio.cs')
if ($LASTEXITCODE) { exit $LASTEXITCODE }

$asks = 'Let stocks\.gooey use this computer\?'
$line = 'send requests to https://api\.coingecko\.com'

function In-Window {
  Say '--- the Web window: the first open asks'
  Settings '--forget'; Settings '--forget-access'
  Forget-Lookups
  Double-Click $stocks
  Pick 'Web'
  $p = Window 30
  $t = Wait-Text $p $asks 60
  Say "  $t"
  Check 'a double click on stocks.gooey asks first' ($t -match $asks -and $t -match $line -and $t -match 'Nothing of it has run yet')
  Check 'and nothing of the page is drawn' ($t -notmatch 'PLAY MONEY|Get prices')
  Front $p
  [System.Windows.Forms.SendKeys]::SendWait('{ENTER}')
  Start-Sleep -Seconds 2
  $t = Text $p
  Check 'a stray Enter answers nothing' ($t -match $asks)
  Shot $p 'web-1-question'
  Press $p "^Don't allow$"
  Check "Don't allow closes it" ($p.WaitForExit(15000))
  Start-Sleep -Seconds 1
  Check 'nothing of gooey is left running' ($null -eq (Get-Process gooey -ErrorAction SilentlyContinue))
  Check 'nothing was asked of CoinGecko, and no answer was kept' (-not (Looked-Up) -and (Answers) -eq 0)

  Say '--- the same from a prompt: the exit code, and Escape'
  $p = Start-Process $exe -ArgumentList '--engine', 'web', "`"$stocks`"" -NoNewWindow -PassThru
  [void]$p.Handle
  $w = Window 30
  Check 'it asks again after a no' ((Wait-Text $w $asks 60) -match $asks)
  Front $w
  [System.Windows.Forms.SendKeys]::SendWait('{ESC}')
  $ended = $p.WaitForExit(15000)
  Check "Escape is a no, and gooey exits 1 ($(if ($ended) { $p.ExitCode }))" ($ended -and $p.ExitCode -eq 1)

  Say '--- allowed'
  Double-Click $stocks
  $p = Window 60
  Check 'it still asks' ((Wait-Text $p $asks 60) -match $asks)
  Check 'and nothing was asked of CoinGecko so far' (-not (Looked-Up))
  Press $p '^Allow$'
  $t = Wait-Text $p 'Get prices' 60
  Check 'Allow opens the page' ($t -match 'PLAY MONEY' -and $t -notmatch $asks)
  Press $p 'Get prices'
  $t = Wait-Text $p 'Prices from' 40
  Say "  $t"
  Check 'live prices show' ($t -match 'Prices from' -and $t -notmatch "Couldn't get prices|ERROR")
  Check 'which did ask where CoinGecko is' (Looked-Up)
  Shot $p 'web-2-allowed-live-prices'
  Close-All

  Say '--- opened again'
  Double-Click $stocks
  $p = Window 60
  $t = Wait-Text $p "Get prices|$asks" 60
  Check 'the second open does not ask' ($t -match 'Get prices' -and $t -notmatch $asks)
  Shot $p 'web-3-second-open'
  Close-All

  Say '--- gooey settings --forget-access'
  Settings '--forget-access'
  Double-Click $stocks
  $p = Window 60
  $t = Wait-Text $p "Get prices|$asks" 60
  Check 'it asks again' ($t -match $asks)
  Shot $p 'web-4-after-forget-access'
  Press $p '^Allow$'
  Check 'Allow opens the page' ((Wait-Text $p 'Get prices' 60) -match 'Get prices')
  Close-All

  Say '--- the page now wants one more address'
  [System.IO.File]::WriteAllText($stocks, $page.Replace($want, $other))
  Double-Click $stocks
  $p = Window 60
  $t = Wait-Text $p "Get prices|$asks" 60
  Say "  $t"
  Check 'it asks again, with both addresses' ($t -match $asks -and $t -match "$line, https://www\.coingecko\.com")
  Shot $p 'web-5-changed-want'
  Press $p "^Don't allow$"
  Check "Don't allow closes it" ($p.WaitForExit(15000))
  [System.IO.File]::WriteAllText($stocks, $page)
  Double-Click $stocks
  $p = Window 60
  $t = Wait-Text $p "Get prices|$asks" 60
  Check 'as it was, its earlier yes still holds' ($t -match 'Get prices' -and $t -notmatch $asks)
  Close-All

  Say '--- folder.gooey'
  Double-Click $folder
  $p = Window 60
  $t = Wait-Text $p 'Let folder\.gooey use this computer\?' 60
  Say "  $t"
  Check 'folder.gooey asks for its own folder, by its whole path' ($t -match ('read the files in ' + [regex]::Escape($docs)))
  Shot $p 'web-6-folder-question'
  Press $p '^Allow$'
  [void](Wait-Text $p 'What is in this folder' 60)
  Front $p
  [System.Windows.Forms.SendKeys]::SendWait('{ENTER}') # its one button, Look, has the focus
  $t = Wait-Text $p 'budget\.gooey +\d+ bytes' 30
  Check 'and lists it' ($t -match 'budget\.gooey +\d+ bytes')
  Shot $p 'web-7-folder-allowed'
}

function In-Console {
  $asks = 'stocks\.gooey asks to use this computer\. It wants to:'
  $yn = 'Allow this, now and the next times it opens\? \[y/N\]'
  Say '--- Console: the first open asks'
  [System.IO.File]::WriteAllText($stocks, $page)
  Settings '--forget'; Settings '--forget-access'
  Forget-Lookups
  Double-Click $stocks
  Pick 'Console'
  $c = Shell-Id 30
  $t = Con-Wait $c $yn 60
  Say $t
  Check 'a double click on stocks.gooey asks first' ($t -match $asks -and $t -match $line -and $t -match 'Nothing of it has run yet' -and $t -match $yn)
  Con-Shot $c 'console-1-question'
  Con-Send $c "n`r"
  $t = Con-Wait $c 'Press any key' 20
  Say $t
  Check 'a no says so, with exit code 1' ($t -match 'stocks\.gooey was not allowed that, so it was not opened' -and $t -match 'exited with code 1')
  Check 'nothing was asked of CoinGecko, and no answer was kept' (-not (Looked-Up) -and (Answers) -eq 0)
  Con-Shot $c 'console-2-not-allowed'
  Close-All

  Say '--- Enter alone is a no'
  Double-Click $stocks
  $c = Shell-Id 60
  Check 'it asks again after a no' ((Con-Wait $c $yn 60) -match $asks)
  Con-Send $c "`r"
  Check 'Enter alone is a no' ((Con-Wait $c 'Press any key' 20) -match 'was not allowed that')
  Close-All

  Say '--- allowed'
  Double-Click $stocks
  $c = Shell-Id 60
  Check 'it still asks' ((Con-Wait $c $yn 60) -match $asks)
  Con-Send $c "y`r"
  $t = Con-Wait $c 'Get prices' 60
  Check 'y opens the page' ($t -match 'PLAY MONEY' -and $t -notmatch $asks)
  Con-Send $c "`r" # the first button has the focus: Get prices
  $t = Con-Wait $c 'Prices from' 40
  Say $t
  Check 'live prices show' ($t -match 'Prices from' -and $t -notmatch "Couldn't get prices|ERROR")
  Con-Shot $c 'console-3-allowed-live-prices'
  Close-All

  Say '--- opened again'
  Double-Click $stocks
  $c = Shell-Id 60
  $t = Con-Wait $c "Get prices|$yn" 60
  Check 'the second open does not ask' ($t -match 'Get prices' -and $t -notmatch $asks)
  Con-Shot $c 'console-4-second-open'
  Close-All

  Say '--- and the window takes the yes that the console was given'
  $p = Start-Process $exe -ArgumentList '--engine', 'web', "`"$stocks`"" -NoNewWindow -PassThru
  $w = Window 30
  $t = Wait-Text $w 'Get prices|use this computer' 60
  Check 'the window does not ask' ($t -match 'Get prices' -and $t -notmatch 'use this computer')
  Close-All

  Say '--- gooey settings --forget-access'
  Settings '--forget-access'
  Double-Click $stocks
  $c = Shell-Id 60
  Check 'it asks again' ((Con-Wait $c "Get prices|$yn" 60) -match $asks)
  Con-Shot $c 'console-5-after-forget-access'
  Con-Send $c "yes`r"
  Check 'yes opens the page' ((Con-Wait $c 'Get prices' 60) -match 'Get prices')
  Close-All

  Say '--- the page now wants one more address'
  [System.IO.File]::WriteAllText($stocks, $page.Replace($want, $other))
  Double-Click $stocks
  $c = Shell-Id 60
  $t = Con-Wait $c "Get prices|$yn" 60
  Say $t
  Check 'it asks again, with both addresses' ($t -match $asks -and $t -match "$line, https://www\.coingecko\.com")
  Con-Shot $c 'console-6-changed-want'
  Con-Send $c "n`r"
  [void](Con-Wait $c 'Press any key' 20)
  Close-All
  [System.IO.File]::WriteAllText($stocks, $page)

  Say '--- folder.gooey'
  Double-Click $folder
  $c = Shell-Id 60
  $t = Con-Wait $c $yn 60
  Say $t
  Check 'folder.gooey asks for its own folder, by its whole path' ($t -match ('read the files in ' + [regex]::Escape($docs)))
  Con-Shot $c 'console-7-folder-question'
  Con-Send $c "y`r"
  [void](Con-Wait $c 'What is in this folder' 60)
  Con-Send $c "`r"
  $t = Con-Wait $c 'budget\.gooey +\d+ bytes' 30
  Check 'and lists it' ($t -match 'budget\.gooey +\d+ bytes')
  Con-Shot $c 'console-8-folder-allowed'
}

$p = Start-Process $exe -ArgumentList 'register' -NoNewWindow -PassThru -Wait
(New-Object -ComObject Shell.Application).MinimizeAll()
Start-Sleep -Seconds 1
# Each part runs whatever the other found; one that stops is a failure.
foreach ($part in 'In-Window', 'In-Console') {
  try { & $part } catch { Check "${part}: $_ $($_.ScriptStackTrace)" $false }
  finally {
    $p = Window 1
    if ($p -and $failed.Count) { try { Say "  left on screen: $(Text $p)"; Shot $p "$part-stopped" } catch { } }
    Close-All
  }
}
if ($failed.Count) { Say "$($failed.Count) checks failed"; exit 1 }
Say 'every check passed'
exit 0
