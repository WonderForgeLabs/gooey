# windows-modules.ps1 -Kit DIR -Evidence DIR: DIR holds gooey.exe,
# gooey-registry.exe, modules\ and the pages that download from it. It opens
# the pages with no server, with the server, with a wrong Digest, with a
# server whose module was changed, and from the cache with the server gone;
# it fails when a page opens that must not, or does not when it must.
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
}
'@
New-Item -ItemType Directory -Force $Evidence | Out-Null
$log = Join-Path $Evidence 'log.txt'
$exe = Join-Path $Kit 'gooey.exe'
$cache = Join-Path $env:LOCALAPPDATA 'gooey\packs'
$pages = 'budget', 'diner', 'trip', 'secret'
$failed = New-Object System.Collections.Generic.List[string]
$script:server = $null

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
  } finally { $g.Dispose(); $bmp.Dispose() }
}
# Runs gooey and returns its exit code and what it printed.
function Gooey([string[]]$arguments) {
  $psi = New-Object System.Diagnostics.ProcessStartInfo $exe
  $psi.Arguments = ($arguments | ForEach-Object { "`"$_`"" }) -join ' '
  $psi.UseShellExecute = $false
  $psi.RedirectStandardOutput = $true
  $psi.RedirectStandardError = $true
  $p = [System.Diagnostics.Process]::Start($psi)
  $out = $p.StandardOutput.ReadToEndAsync()
  $err = $p.StandardError.ReadToEndAsync()
  if (-not $p.WaitForExit(90000)) { $p.Kill(); return @{ code = -1; text = 'did not end in 90 s' } }
  $text = ($out.Result + $err.Result).Trim()
  Say "  gooey $($arguments -join ' ') -> exit $($p.ExitCode)$(if ($text) { ": $text" })"
  return @{ code = $p.ExitCode; text = $text }
}
function Page([string]$name) { return Join-Path $Kit "$name.gooey" }
function Clear-Cache { if (Test-Path $cache) { Remove-Item -Recurse -Force $cache } }
function Cached { return @(Get-ChildItem (Join-Path $cache 'sha256') -File -ErrorAction SilentlyContinue) }
function Start-Server([string]$root) {
  $script:server = Start-Process (Join-Path $Kit 'gooey-registry.exe') -ArgumentList '-addr', '127.0.0.1:5000', "`"$root`"" -PassThru -WindowStyle Hidden
  for ($i = 0; $i -lt 50; $i++) {
    $c = New-Object System.Net.Sockets.TcpClient
    try { $c.Connect('127.0.0.1', 5000); return } catch { Start-Sleep -Milliseconds 200 } finally { $c.Dispose() }
  }
  throw 'the module server did not start'
}
function Stop-Server {
  if ($script:server -and -not $script:server.HasExited) { $script:server.Kill(); $script:server.WaitForExit() }
  $script:server = $null
}
function Stop-Gooey {
  Get-Process gooey -ErrorAction SilentlyContinue | Stop-Process -Force
  Start-Sleep -Seconds 1
}
# The page's text as UI Automation, Windows' accessibility interface, reads it.
function Web-Text([string]$pattern, [int]$seconds) {
  $until = (Get-Date).AddSeconds($seconds)
  $text = ''
  do {
    Start-Sleep -Seconds 1
    $p = Get-Process gooey -ErrorAction SilentlyContinue | Where-Object { $_.MainWindowHandle -ne 0 } | Select-Object -First 1
    if (-not $p) { continue }
    try {
      $root = [System.Windows.Automation.AutomationElement]::FromHandle($p.MainWindowHandle)
      $all = $root.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition)
      $text = (@(foreach ($e in $all) { try { $e.Current.Name } catch { } }) | Where-Object { $_ } | Select-Object -Unique) -join ' | '
    } catch { }
  } while ($text -notmatch $pattern -and (Get-Date) -lt $until)
  if ($p) { [void][Win]::ShowWindow($p.MainWindowHandle, 5); [void][Win]::SetForegroundWindow($p.MainWindowHandle); Start-Sleep -Seconds 1 }
  return $text
}

try {
  Say "gooey.exe sha256 $((Get-FileHash $exe -Algorithm SHA256).Hash.ToLower())"
  Say "gooey-registry.exe sha256 $((Get-FileHash (Join-Path $Kit 'gooey-registry.exe') -Algorithm SHA256).Hash.ToLower())"
  Clear-Cache

  Say '--- no server, nothing downloaded yet'
  $r = Gooey '--check', (Page 'budget')
  Check 'with no server a page says what it cannot reach' ($r.code -eq 1 -and $r.text -match 'cannot reach 127\.0\.0\.1:5000')
  $r = Gooey '--offline', '--check', (Page 'budget')
  Check 'offline with nothing downloaded it says so' ($r.code -eq 1 -and $r.text -match 'is not in the pack cache, and gooey is offline')
  Check 'nothing was saved' ((Cached).Count -eq 0)

  Say '--- the server is on'
  Start-Server (Join-Path $Kit 'modules')
  $r = Gooey '--check', (Page 'tampered')
  Check 'a wrong Digest is refused' ($r.code -eq 1)
  Check 'and nothing was saved' ((Cached).Count -eq 0)
  foreach ($page in $pages) {
    $r = Gooey '--check', (Page $page)
    Check "$page.gooey downloads its modules" ($r.code -eq 0)
  }
  $files = Cached
  Say "downloaded: $(($files | ForEach-Object { "$($_.Name.Substring(0, 12))... $($_.Length) bytes" }) -join ', ')"
  Check 'five modules were downloaded' ($files.Count -eq 5)
  $wrong = @($files | Where-Object { (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower() -ne $_.Name })
  Check 'each file is what its digest says' ($files.Count -gt 0 -and $wrong.Count -eq 0)
  $math = (Select-String -Path (Join-Path $Kit 'modules\digests.txt') -Pattern '^(sha256:[0-9a-f]{64})\s+math\.wasm').Matches[0].Groups[1].Value
  $r = Gooey 'pull', 'gooey://127.0.0.1:5000/packs/math:v1'
  Check 'gooey pull prints the line a page needs' ($r.text -eq "Source=`"gooey://127.0.0.1:5000/packs/math`" Digest=`"$math`"")

  Say '--- the pages, drawn; Web first, from an empty cache'
  Clear-Cache
  $see = @{
    budget = 'left over \$550\.00'; diner = 'each pays \$13\.42'
    trip = 'nights away: 7'; secret = 'Phhw ph dw qrrq'
  }
  foreach ($page in $pages) {
    Start-Process $exe -ArgumentList '--engine', 'web', "`"$(Page $page)`""
    $t = Web-Text $see[$page] 60
    Say "  $page in a window: $t"
    Check "$page.gooey shows its modules' answers in a window" ($t -match $see[$page])
    Shot "$page-web"
    Stop-Gooey
  }
  $keys = @{
    budget = @('{END}0'); diner = @('{TAB}{TAB} {TAB}{TAB} ')
    trip = @('{TAB}{TAB}{END}{BACKSPACE}{BACKSPACE}26'); secret = @('{END} tomorrow')
  }
  foreach ($page in $pages) {
    Start-Process conhost.exe -ArgumentList "`"$exe`" `"$(Page $page)`""
    Start-Sleep -Seconds 6
    foreach ($k in $keys[$page]) { [System.Windows.Forms.SendKeys]::SendWait($k) }
    Start-Sleep -Seconds 2
    Check "$page.gooey runs in a console" ($null -ne (Get-Process gooey -ErrorAction SilentlyContinue))
    Shot "$page-console"
    Stop-Gooey
  }

  Say '--- the server is gone, the modules are here'
  Stop-Server
  foreach ($page in $pages) {
    $r = Gooey '--offline', '--check', (Page $page)
    Check "$page.gooey opens offline from what was downloaded" ($r.code -eq 0)
  }
  $r = Gooey '--check', (Page 'budget')
  Check 'and without --offline' ($r.code -eq 0)

  Say '--- a server whose cipher module was changed by one byte'
  Clear-Cache
  $bad = Join-Path $env:RUNNER_TEMP 'changed'
  Copy-Item -Recurse (Join-Path $Kit 'modules') $bad
  $digest = (Select-String -Path (Join-Path $bad 'digests.txt') -Pattern '^sha256:([0-9a-f]{64})\s+cipher\.wasm').Matches[0].Groups[1].Value
  $blob = Join-Path $bad "packs\cipher\blobs\sha256\$digest"
  Set-ItemProperty $blob IsReadOnly $false
  $bytes = [System.IO.File]::ReadAllBytes($blob)
  $bytes[$bytes.Length - 1] = $bytes[$bytes.Length - 1] -bxor 1
  [System.IO.File]::WriteAllBytes($blob, $bytes)
  Start-Server $bad
  $r = Gooey '--check', (Page 'secret')
  Check 'a changed module is refused' ($r.code -eq 1)
  Check 'and not saved' ((Cached).Count -eq 0)
} finally {
  Stop-Server
  Get-Process gooey -ErrorAction SilentlyContinue | Stop-Process -Force
}
if ($failed.Count) { Say "$($failed.Count) checks failed"; exit 1 }
Say 'every check passed'
exit 0
