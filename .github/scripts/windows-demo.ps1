# windows-demo.ps1 -Build DIR -Evidence DIR: installs DIR\gooey.exe for this
# user, runs `gooey register`, opens hello.gooey through Explorer as a
# double-click does, picks an engine, types into the page, and unregisters.
# Pictures and a log go to the evidence folder. It fails when a registry
# value, the command Explorer ran or the text in the window is not as expected.
param(
  [Parameter(Mandatory)][string]$Build,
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
}
'@
New-Item -ItemType Directory -Force $Evidence | Out-Null
$log = Join-Path $Evidence 'log.txt'
$failed = New-Object System.Collections.Generic.List[string]

function Say([string]$text) { Write-Host $text; Add-Content -Path $log -Value $text -Encoding utf8 }
function Check([string]$what, [bool]$ok) {
  if ($ok) { Say "PASS  $what" } else { Say "FAIL  $what"; $failed.Add($what) }
}
function Shot([string]$name) {
  $b = [System.Windows.Forms.SystemInformation]::VirtualScreen
  $bmp = New-Object System.Drawing.Bitmap $b.Width, $b.Height
  $g = [System.Drawing.Graphics]::FromImage($bmp)
  try {
    $g.CopyFromScreen($b.Location, [System.Drawing.Point]::Empty, $b.Size)
    $bmp.Save((Join-Path $Evidence "$name.png"), [System.Drawing.Imaging.ImageFormat]::Png)
    Say "saved $name.png"
  } catch { Say "no picture ${name}: $_" } finally { $g.Dispose(); $bmp.Dispose() }
}
function Default-Value([string]$key) {
  $k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($key)
  if ($null -eq $k) { return $null }
  try { return $k.GetValue('') } finally { $k.Close() }
}
function Gooey-Window([int]$seconds) {
  $until = (Get-Date).AddSeconds($seconds)
  while ((Get-Date) -lt $until) {
    $p = Get-Process gooey -ErrorAction SilentlyContinue | Where-Object { $_.MainWindowHandle -ne 0 } | Select-Object -First 1
    if ($p) { return $p }
    Start-Sleep -Milliseconds 500
  }
  return $null
}
function Front($p) {
  $p.Refresh()
  [void][Win]::ShowWindow($p.MainWindowHandle, 5)
  [void][Win]::SetForegroundWindow($p.MainWindowHandle)
  Start-Sleep -Seconds 1
}
function Elements($p) {
  $p.Refresh()
  $root = [System.Windows.Automation.AutomationElement]::FromHandle($p.MainWindowHandle)
  return $root.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition)
}
# Every name UI Automation, Windows' accessibility interface, reads in the
# window: the text on the page, read by something that is not gooey.
function Texts($p) {
  $names = foreach ($e in Elements $p) { try { $e.Current.Name } catch { } }
  return @($names | Where-Object { $_ } | Select-Object -Unique)
}
function Wait-Text($p, [string]$pattern, [int]$seconds) {
  $until = (Get-Date).AddSeconds($seconds)
  do {
    try { $t = Texts $p; if (($t -join "`n") -match $pattern) { return $t } } catch { }
    Start-Sleep -Seconds 1
  } while ((Get-Date) -lt $until)
  return @($t)
}
function Element($p, [string]$pattern, $type) {
  foreach ($e in Elements $p) {
    try { if ($e.Current.Name -match $pattern -and $e.Current.ControlType -eq $type) { return $e } } catch { }
  }
  return $null
}
function Open-From-Explorer([string]$file) {
  # explorer.exe FILE hands the file to the shell, which opens it with the
  # handler registered for its type, as a double-click does.
  Start-Process explorer.exe -ArgumentList "`"$file`""
}
function Stop-Gooey {
  Get-Process gooey -ErrorAction SilentlyContinue | ForEach-Object { [void]$_.CloseMainWindow() }
  Start-Sleep -Seconds 3
  Get-Process gooey -ErrorAction SilentlyContinue | Stop-Process -Force
}

# 1. The build.
$dir = Join-Path $env:LOCALAPPDATA 'Programs\gooey'
$docs = Join-Path $env:USERPROFILE 'Documents\Gooey sample'
New-Item -ItemType Directory -Force $dir, $docs | Out-Null
Copy-Item (Join-Path $Build 'gooey.exe') $dir
Copy-Item (Join-Path $Build 'hello.gooey'), (Join-Path $Build 'notes.txt') $docs
$exe = Join-Path $dir 'gooey.exe'
$doc = Join-Path $docs 'hello.gooey'
$os = Get-CimInstance Win32_OperatingSystem
Say "$($os.Caption) $($os.Version)"
Say "gooey.exe sha256 $((Get-FileHash $exe -Algorithm SHA256).Hash.ToLower()), $((Get-Item $exe).Length) bytes, signature: $((Get-AuthenticodeSignature $exe).Status)"
$wv = Get-ItemProperty 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}' -ErrorAction SilentlyContinue
Say "WebView2 runtime: $(if ($wv) { $wv.pv } else { 'not found in the registry' })"
$cb = Get-AuthenticodeSignature "$env:SystemRoot\System32\combase.dll"
Say "combase.dll in System32: $($cb.Status), $($cb.SignerCertificate.Subject)"
$ErrorActionPreference = 'Continue'
Say "gooey --version: $(& $exe --version)"
& $exe --check $doc
Check 'gooey --check hello.gooey exits 0' ($LASTEXITCODE -eq 0)

# 2. Registration.
Check 'nothing handles .gooey before register' ($null -eq (Default-Value 'Software\Classes\.gooey'))
& $exe register
Check 'gooey register exits 0' ($LASTEXITCODE -eq 0)
$ErrorActionPreference = 'Stop'
$prog = Default-Value 'Software\Classes\.gooey'
$command = Default-Value 'Software\Classes\Gooey.Document\shell\open\command'
Say "HKCU\Software\Classes\.gooey = $prog"
Say "HKCU\Software\Classes\Gooey.Document\shell\open\command = $command"
Check '.gooey names Gooey.Document' ($prog -eq 'Gooey.Document')
Check 'the open command is this gooey.exe with --picker' ($command -eq "`"$exe`" --picker `"%1`"")

# 3. A document opened from Explorer, with the Web engine picked.
Open-From-Explorer $doc
$p = Gooey-Window 90
Check 'a gooey window came up' ($null -ne $p)
if ($p) {
  $w = Get-CimInstance Win32_Process -Filter "ProcessId=$($p.Id)"
  $parent = Get-CimInstance Win32_Process -Filter "ProcessId=$($w.ParentProcessId)" -ErrorAction SilentlyContinue
  Say "Windows ran: $($w.CommandLine)  (parent: $($parent.Name))"
  Check 'Explorer ran the registered command on the file' (($w.CommandLine -match '--picker') -and ($w.CommandLine -match 'hello\.gooey') -and ($parent.Name -eq 'explorer.exe'))
  $t = Wait-Text $p 'Always use this' 60
  Say "picker text: $($t -join ' | ')"
  Check 'the picker offers Console and Web' ((($t -join "`n") -match 'Console') -and (($t -join "`n") -match 'Web'))
  Front $p
  Shot '1-picker'
  $radio = [System.Windows.Automation.ControlType]::RadioButton
  $button = [System.Windows.Automation.ControlType]::Button
  $web = Element $p '^Web' $radio
  $open = Element $p '^Open$' $button
  if ($web -and $open) {
    $web.GetCurrentPattern([System.Windows.Automation.SelectionItemPattern]::Pattern).Select()
    Start-Sleep -Seconds 1
    Shot '2-web-picked'
    $open.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke()
  } else {
    Say 'the picker''s controls were not found; using the keyboard'
    Front $p
    [System.Windows.Forms.SendKeys]::SendWait('{DOWN}')
    [System.Windows.Forms.SendKeys]::SendWait('{ENTER}')
  }
  $t = Wait-Text $p 'WORLD' 120
  Say "window text: $($t -join ' | ')"
  Check 'the document is drawn in the window' (($t -join "`n") -match 'hello, WORLD')
  Front $p
  Shot '3-document'

  # 4. It is running, not a picture. The name field has the focus and its
  # caret is at the start.
  [System.Windows.Forms.SendKeys]::SendWait('windows ')
  $t = Wait-Text $p 'WINDOWS WORLD' 30 # all of it: the keys arrive one by one
  Say "after typing: $($t -join ' | ')"
  Check 'typing changes the greeting' (($t -join "`n") -match 'hello, WINDOWS WORLD')
  Shot '4-typed'

  # Tab to the button, past the checkbox and the sizes, and press it: the
  # document reads the file beside it.
  1..3 | ForEach-Object { [System.Windows.Forms.SendKeys]::SendWait('{TAB}'); Start-Sleep -Milliseconds 500 }
  [System.Windows.Forms.SendKeys]::SendWait('{ENTER}')
  $t = Wait-Text $p 'These notes come from' 30
  Check 'the button reads notes.txt' (($t -join "`n") -match 'These notes come from notes\.txt')
  Shot '5-notes'
}
Stop-Gooey

# 5. The same with Console, the picker's first choice.
Open-From-Explorer $doc
$p = Gooey-Window 60
if ($p) {
  [void](Wait-Text $p 'Always use this' 60)
  Front $p
  [System.Windows.Forms.SendKeys]::SendWait('{ENTER}')
  Start-Sleep -Seconds 20
  $c = Get-CimInstance Win32_Process -Filter "Name='gooey.exe'" | Where-Object { $_.CommandLine -notmatch '--picker' }
  Say "console run: $(@($c | ForEach-Object { $_.CommandLine }) -join ' ; ')"
  Check 'Console runs the document in a terminal' ($null -ne $c)
  Shot '6-console'
}
Stop-Gooey

# 6. Unregister.
$ErrorActionPreference = 'Continue'
& $exe unregister
Check 'gooey unregister exits 0' ($LASTEXITCODE -eq 0)
Check 'both registry entries are gone' (($null -eq (Default-Value 'Software\Classes\.gooey')) -and ($null -eq (Default-Value 'Software\Classes\Gooey.Document\shell\open\command')))

if ($failed.Count) { Say "$($failed.Count) checks failed"; exit 1 }
Say 'every check passed'
exit 0
