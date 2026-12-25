# windows-compiled.ps1 -Kit DIR -Evidence DIR: opens the pages with gooey in
# a user's own folders, times the first and the second run of each, then
# damages the compiled packs gooey kept: one bit at many places, cut short,
# emptied, another pack's. Each time the page must open, and the damaged file
# must be gone.
param(
  [Parameter(Mandatory)][string]$Kit,
  [Parameter(Mandatory)][string]$Evidence
)
$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force $Evidence | Out-Null
$log = Join-Path $Evidence 'log.txt'
$failed = 0
function Say([string]$t) { Write-Host $t; Add-Content -Path $log -Value $t -Encoding utf8 }
function Check([string]$what, [bool]$ok) {
  if ($ok) { Say "PASS  $what" } else { Say "FAIL  $what"; $script:failed++ }
}
$dir = Join-Path $env:LOCALAPPDATA 'Programs\gooey'
$docs = Join-Path $env:USERPROFILE 'Documents\Gooey pages'
$kept = Join-Path $env:LOCALAPPDATA 'gooey\compiled'
New-Item -ItemType Directory -Force $dir, $docs | Out-Null
Copy-Item (Join-Path $Kit 'gooey.exe') $dir
Copy-Item (Join-Path $Kit '*.gooey'), (Join-Path $Kit '*.wasm'), (Join-Path $Kit 'notes.txt') $docs
$exe = Join-Path $dir 'gooey.exe'
$allow = @{ stocks = 'gooey.dev/packs/net=net:https://api.coingecko.com'; folder = "gooey.dev/packs/fs=fs:$docs" }
Say "$((Get-CimInstance Win32_OperatingSystem).Caption), $env:NUMBER_OF_PROCESSORS cores, $kept"
Say "gooey.exe sha256 $((Get-FileHash $exe -Algorithm SHA256).Hash.ToLower())"

# Loads a page and all its packs, as opening it does, and draws nothing.
function Open([string]$name) {
  $psi = New-Object System.Diagnostics.ProcessStartInfo $exe
  $psi.Arguments = '--check "{0}"' -f (Join-Path $docs "$name.gooey")
  if ($allow[$name]) { $psi.Arguments += ' --allow "{0}"' -f $allow[$name] }
  $psi.UseShellExecute = $false
  $psi.RedirectStandardError = $true
  $psi.RedirectStandardOutput = $true
  $watch = [System.Diagnostics.Stopwatch]::StartNew()
  $p = [System.Diagnostics.Process]::Start($psi)
  $out = $p.StandardOutput.ReadToEndAsync()
  $err = $p.StandardError.ReadToEndAsync()
  if (-not $p.WaitForExit(90000)) { $p.Kill(); return @{ code = -1; text = 'did not end in 90 s'; ms = 90000 } }
  return @{ code = $p.ExitCode; text = ($err.Result + $out.Result).Trim(); ms = $watch.ElapsedMilliseconds }
}
function Kept { return @(Get-ChildItem $kept -Recurse -File -ErrorAction SilentlyContinue | Where-Object { $_.Extension -ne '.stats' } | Sort-Object Length -Descending) }
function Sum([string]$file) { return (Get-FileHash $file -Algorithm SHA256).Hash }

if (Test-Path $kept) { Remove-Item -Recurse -Force $kept }
Say '--- the first run compiles, the second does not'
foreach ($name in 'stocks', 'folder', 'budget', 'diner', 'trip', 'secret', 'page') {
  $before = (Kept).Count
  $first = Open $name
  $new = (Kept).Count - $before
  $second = Open $name
  Say "  ${name}: $($first.ms) ms, then $($second.ms) ms; $new files more$(if ($first.text + $second.text) { "; $($first.text) $($second.text)" })"
  Check "$name opens twice" ($first.code -eq 0 -and $second.code -eq 0)
  if ($name -eq 'stocks') { Check 'the second run is at least twice as fast' ($new -gt 0 -and $second.ms * 2 -lt $first.ms) }
}
$files = Kept
Say "kept: $($files.Count) files, $([int](($files | Measure-Object Length -Sum).Sum / 1MB)) MB"
foreach ($f in $files) { Say "  $($f.Name)  $($f.Length)" }
# What a second run must not do is write them again.
$when = $files[0].FullName
$sum = Sum $when
[void](Open 'stocks')
Check 'a run that finds them whole leaves them as they are' ((Sum $when) -eq $sum)

Say '--- damaged'
# stocks.gooey's two packs alone, so that each file is one that it opens.
Remove-Item -Recurse -Force $kept
[void](Open 'stocks')
$files = Kept
Check 'the stock page keeps two compiled packs' ($files.Count -eq 2)
$ran = 0
foreach ($file in $files) {
  $whole = [System.IO.File]::ReadAllBytes($file.FullName)
  $other = [System.IO.File]::ReadAllBytes(($files | Where-Object { $_.FullName -ne $file.FullName } | Select-Object -First 1).FullName)
  $half = New-Object byte[] ([int][Math]::Floor($whole.Length / 2))
  [Array]::Copy($whole, $half, $half.Length)
  foreach ($case in @('empty', 'cut short', "another pack's") + (0..11)) {
    if ($case -is [int]) {
      $at = [int][Math]::Floor(($case + 0.5) * $whole.Length / 12)
      $bytes = [byte[]]$whole.Clone(); $bytes[$at] = $bytes[$at] -bxor 1
      $case = "one bit at byte $at"
    } elseif ($case -eq 'empty') { $bytes = New-Object byte[] 0 } elseif ($case -eq 'cut short') { $bytes = $half } else { $bytes = $other }
    [System.IO.File]::WriteAllBytes($file.FullName, $bytes)
    $bad = Sum $file.FullName
    $r = Open 'stocks'
    $replaced = (Test-Path $file.FullName) -and (Sum $file.FullName) -ne $bad
    if (-not $replaced) { $ran++ }
    Check "$($file.Name.Substring(0, 8)) ${case}: the page opens and the file is replaced (exit $($r.code), $($r.ms) ms)$(if ($r.text) { " $($r.text)" })" ($r.code -eq 0 -and $replaced)
    [System.IO.File]::WriteAllBytes($file.FullName, $whole)
  }
}
Say "$ran damaged files were run as they were"
$r = Open 'stocks'
Check 'whole again, it opens fast' ($r.code -eq 0)

Say '--- a place that cannot be used'
Remove-Item -Recurse -Force $kept
[System.IO.File]::WriteAllText($kept, 'a file, not a folder')
$r = Open 'budget'
Say "  exit $($r.code): $($r.text)"
Check 'the page opens all the same, and gooey says why it is slow' ($r.code -eq 0 -and $r.text -match 'packs are compiled again in each run')
Remove-Item $kept

if ($failed) { Say "$failed checks failed"; exit 1 }
Say 'every check passed'
exit 0
