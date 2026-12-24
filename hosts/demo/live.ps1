# live.ps1 GOOEY_DEMO.exe: opens the demo in a Windows console of its own,
# as a double-click does, types into it, and reads the console's screen
# back from Windows to check that the results change. With -Reach, the page
# whose packs read a folder, fetch an address and run a command, against
# the web servers of site_for_demo.py.
param([Parameter(Mandatory)][string]$Demo, [switch]$Reach)
$ErrorActionPreference = 'Stop'
Add-Type @'
using System;
using System.Runtime.InteropServices;
using System.Text;

public static class Con {
  [StructLayout(LayoutKind.Sequential)] struct Coord { public short X, Y; }
  [StructLayout(LayoutKind.Sequential)] struct Rect { public short L, T, R, B; }
  [StructLayout(LayoutKind.Sequential)] struct Info { public Coord Size, Cursor; public ushort Attr; public Rect Window; public Coord Max; }
  [StructLayout(LayoutKind.Explicit, CharSet = CharSet.Unicode)] struct Input {
    [FieldOffset(0)] public ushort Type;
    [FieldOffset(4)] public int Down;
    [FieldOffset(8)] public ushort Repeat;
    [FieldOffset(10)] public ushort Key;
    [FieldOffset(12)] public ushort Scan;
    [FieldOffset(14)] public char Char;
    [FieldOffset(16)] public uint Ctrl;
  }
  [DllImport("kernel32")] static extern bool FreeConsole();
  [DllImport("kernel32", SetLastError = true)] static extern bool AttachConsole(uint pid);
  [DllImport("kernel32", SetLastError = true, CharSet = CharSet.Unicode)] static extern IntPtr CreateFileW(string n, uint a, uint s, IntPtr p, uint d, uint f, IntPtr t);
  [DllImport("kernel32", SetLastError = true)] static extern bool GetConsoleScreenBufferInfo(IntPtr h, out Info i);
  [DllImport("kernel32", SetLastError = true, CharSet = CharSet.Unicode)] static extern bool ReadConsoleOutputCharacterW(IntPtr h, StringBuilder s, uint n, Coord at, out uint read);
  [DllImport("kernel32", SetLastError = true, CharSet = CharSet.Unicode)] static extern bool WriteConsoleInputW(IntPtr h, Input[] i, uint n, out uint written);

  static IntPtr Open(string name) { return CreateFileW(name, 0xC0000000, 3, IntPtr.Zero, 3, 0, IntPtr.Zero); }
  static void Check(bool ok, string what) { if (!ok) throw new Exception(what + ": error " + Marshal.GetLastWin32Error()); }

  public static void Attach(uint pid) { FreeConsole(); Check(AttachConsole(pid), "AttachConsole"); }

  // The rows in the console's window, as Windows holds them. CONOUT$ is
  // opened on each read: it names the active screen buffer.
  public static string Screen() {
    IntPtr h = Open("CONOUT$");
    Info i; Check(GetConsoleScreenBufferInfo(h, out i), "GetConsoleScreenBufferInfo");
    var all = new StringBuilder();
    for (short y = i.Window.T; y <= i.Window.B; y++) {
      var row = new StringBuilder(i.Size.X + 1); uint n;
      Check(ReadConsoleOutputCharacterW(h, row, (uint)i.Size.X, new Coord { X = 0, Y = y }, out n), "ReadConsoleOutputCharacterW");
      all.Append(row.ToString(0, Math.Min((int)n, row.Length)).TrimEnd()).Append('\n');
    }
    return all.ToString();
  }

  public static void Key(char c, ushort key, uint ctrl) {
    var down = new Input { Type = 1, Down = 1, Repeat = 1, Key = key, Char = c, Ctrl = ctrl };
    var up = down; up.Down = 0; uint n;
    Check(WriteConsoleInputW(Open("CONIN$"), new[] { down, up }, 2, out n), "WriteConsoleInputW");
  }
}
'@
[Console]::OutputEncoding = [Text.Encoding]::UTF8
$failed = 0
$lines = New-Object System.Collections.Generic.List[string]
function Check([string]$what, [bool]$ok) {
  $lines.Add("$(if ($ok) { 'PASS' } else { 'FAIL' })  $what")
  if (-not $ok) { $script:failed++ }
}
function Until([string]$pattern, [int]$seconds) {
  $end = (Get-Date).AddSeconds($seconds)
  do {
    $s = [Con]::Screen()
    if ($s -match $pattern) { return $s }
    Start-Sleep -Milliseconds 200
  } while ((Get-Date) -lt $end)
  return $s
}

# conhost.exe opens the console window that a double-click opens where
# Windows Terminal is not the default.
$exe = (Resolve-Path $Demo).Path
$arguments = "`"$exe`""
$site = $null
if ($Reach) {
  $start = [Diagnostics.ProcessStartInfo]::new('python', "`"$PSScriptRoot/site_for_demo.py`"")
  $start.RedirectStandardInput = $true
  $start.RedirectStandardOutput = $true
  $site = [Diagnostics.Process]::Start($start)
  $arguments += " reach $($site.StandardOutput.ReadLine())/"
}
$console = Start-Process conhost.exe -ArgumentList $arguments -PassThru
$end = (Get-Date).AddSeconds(30)
do {
  Start-Sleep -Milliseconds 200
  $p = Get-Process ([IO.Path]::GetFileNameWithoutExtension($exe)) -ErrorAction SilentlyContinue | Select-Object -First 1
} while (-not $p -and (Get-Date) -lt $end)
if (-not $p) { throw 'the demo did not start' }
# Held from here on, or Windows forgets the exit code with the process.
$null = $p.Handle
try {
  [Con]::Attach($p.Id)
  if ($Reach) {
    function Send-Tab([int]$n) { for ($i = 0; $i -lt $n; $i++) { [Con]::Key([char]9, 9, 0) } }
    function Send-Text([string]$text) { foreach ($c in $text.ToCharArray()) { [Con]::Key($c, 0, 0) } }
    function Send-End { [Con]::Key([char]0, 0x23, 0x100) }
    function Send-BackTab { [Con]::Key([char]9, 9, 0x10) }
    # What whoami prints. PowerShell runs no program once its console is gone.
    $me = [Security.Principal.WindowsIdentity]::GetCurrent().Name
    Check 'the page opened' ((Until 'Upper\s+TYPE HERE' 180) -match 'Upper\s+TYPE HERE')
    Check 'env.wasm read USERNAME' ([Con]::Screen() -match "USERNAME $([regex]::Escape($env:USERNAME))")
    Send-Tab 1; Send-Text ' '
    Check 'fs.wasm listed the folder: env.wasm is in it' ((Until 'env\.wasm  \d+ bytes' 20) -match 'env\.wasm  \d+ bytes')
    Send-Tab 1; Send-End; Send-Text '.'; Send-BackTab; Send-Text ' '
    Check 'and not the one above it' ((Until 'not a valid path' 20) -match 'not a valid path')
    Send-Tab 3; Send-Text ' '
    $s = Until 'hello from the site it may reach' 20
    Check 'net.wasm got the page' ($s -match 'hello from the site it may reach')
    Send-Tab 1; Send-End; Send-Text 'away'; Send-BackTab; Send-Text ' '
    $s = Until 'this package is not allowed' 20
    Check 'and is not let through to another site' ($s -match 'this package is not allowed')
    $site.StandardInput.WriteLine()
    Check 'which got no request' ($site.StandardOutput.ReadLine() -eq '0')
    Send-Tab 2; Send-Text ' '
    $who = "Ran\s+$([regex]::Escape($me))"
    Check "exec.wasm ran whoami: $me" ((Until $who 20) -match $who)
    Send-Tab 1; Send-Text ' '; Send-Tab 1; Send-End; Send-Text '!'
    $s = Until 'RUNS!' 3
    Check 'while a command runs, typing still works' ($s -match 'RUNS!' -and $s -match $who)
    Check 'and then its result comes' ((Until 'done, 4 seconds later' 20) -match 'done, 4 seconds later')
    $lines.Add([Con]::Screen())
  } else {
  $s = Until 'WONDERFORGE' 180
  $lines.Add($s)
  Check 'the page opened in a Windows console' ($s -match 'Upper\s+WONDERFORGE' -and $s -match '\[x\] condition')
  [Con]::Key([char]0, 0x23, 0x100)  # End, one of the enhanced keys
  foreach ($c in ' yo'.ToCharArray()) { [Con]::Key($c, 0, 0) }
  $s = Until 'Upper\s+WONDERFORGE YO' 30
  Start-Sleep -Milliseconds 500
  $s = [Con]::Screen()
  $lines.Add($s)
  Check 'typing changed Upper and Replace' ($s -match 'Upper\s+WONDERFORGE YO' -and $s -match 'Replace\s+w0nderf0rge y0')
  }
  [Con]::Key([char]3, 0x43, 8)
  Check 'ctrl+c quits with 0' ($p.WaitForExit(20000) -and $p.ExitCode -eq 0)
} finally {
  if (-not $p.HasExited) { $p.Kill() }
  if ($site) { $site.Kill() }
  $lines | ForEach-Object { Write-Host $_ }
}
exit $failed
