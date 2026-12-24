# run.ps1 -Exe GOOEY.EXE -Packs DIR -Pictures DIR -Evidence DIR: compares every
# sample page in the Web window with the same page in the console, once in cells
# and once changing the window's look after every step (parity.mjs). For a
# throwaway CI machine: it changes console settings and lets WebView2 be
# debugged on a local port, and its caller must be an administrator. It uses
# the machine's own Node (22 or newer) and the C# compiler that Windows has.
param(
  [Parameter(Mandatory)][string]$Exe,
  [Parameter(Mandatory)][string]$Packs,
  [Parameter(Mandatory)][string]$Pictures,
  [Parameter(Mandatory)][string]$Evidence
)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path "$PSScriptRoot\..\..\..").Path
$tmp = Join-Path $env:RUNNER_TEMP 'parity'
$pages = New-Item -ItemType Directory -Force "$tmp\pages"
$samples = "$repo\hosts\player\samples"

Copy-Item "$samples\hello.gooey", "$samples\notes.txt", "$samples\pictures\*.gooey" $pages
Copy-Item -Recurse "$samples\more\*" $pages
Copy-Item "$Pictures\*.png" $pages
# The pages with packs, their digests filled in, less the two that parity.mjs
# names as unopened; the Rust tests hold both of those to what they should do.
Copy-Item "$Packs\*.wasm", "$Packs\*.gooey" $pages -Exclude 'tampered.gooey', 'download.gooey'

$conio = "$tmp\conio.exe"
& "$env:SystemRoot\Microsoft.NET\Framework64\v4.0.30319\csc.exe" /nologo /r:System.Drawing.dll "/out:$conio" "$PSScriptRoot\conio.cs"
if ($LASTEXITCODE) { exit $LASTEXITCODE }

# Consoles in conhost, whose window can be found and read, and not in this
# image's Windows Terminal; and large enough for every page.
$conhost = '{B23D10C0-E52E-411E-9D5B-C09FDF709C7D}'
New-Item -Force 'HKCU:\Console\%%Startup' | Out-Null
foreach ($n in 'DelegationConsole', 'DelegationTerminal') { New-ItemProperty -Force 'HKCU:\Console\%%Startup' -Name $n -Value $conhost | Out-Null }
foreach ($n in 'WindowSize', 'ScreenBufferSize') { New-ItemProperty -Force HKCU:\Console -Name $n -PropertyType DWord -Value (42 * 65536 + 124) | Out-Null }
New-ItemProperty -Force HKCU:\Console -Name FaceName -Value Consolas | Out-Null
New-ItemProperty -Force HKCU:\Console -Name FontSize -PropertyType DWord -Value (16 * 65536) | Out-Null
$policy = 'HKLM:\SOFTWARE\Policies\Microsoft\Edge\WebView2\AdditionalBrowserArguments'
New-Item -Force $policy | Out-Null
New-ItemProperty -Force $policy -Name (Split-Path -Leaf $Exe) -Value '--remote-debugging-port=9333' | Out-Null

$failed = 0
foreach ($look in 'cells', 'switch') {
  [string[]]$flag = @(if ($look -eq 'switch') { '--switch' })
  node "$PSScriptRoot\parity.mjs" $Exe $pages $conio (Join-Path $Evidence $look) @flag
  if ($LASTEXITCODE) { $failed = 1 }
}
exit $failed
