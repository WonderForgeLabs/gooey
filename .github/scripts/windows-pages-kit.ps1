# windows-pages-kit.ps1 -Kit DIR -Pages DIR -Out DIR: puts the pages of
# -Pages, and the module files they name, into the kit an earlier build made.
# Each module is that kit's own, copied from its modules\ and checked against
# digests.txt, so the pages fit the exe and the server already there. The
# files it adds or replaces also go to -Out, with their digests.
param(
  [Parameter(Mandatory)][string]$Kit,
  [Parameter(Mandatory)][string]$Pages,
  [Parameter(Mandatory)][string]$Out
)
$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force $Out | Out-Null
$digests = @{}
foreach ($line in Get-Content (Join-Path $Kit 'modules\digests.txt')) {
  if ($line -match '^sha256:([0-9a-f]{64})\s+([a-z]+)\.wasm$') { $digests[$Matches[2]] = $Matches[1] }
}
foreach ($page in Get-ChildItem $Pages -File) {
  $text = [System.IO.File]::ReadAllText($page.FullName)
  foreach ($name in $digests.Keys) { $text = $text.Replace("@$name@", "sha256:$($digests[$name])") }
  if ($text -match 'Digest="@') { throw "$($page.Name) names a module this kit does not have" }
  [System.IO.File]::WriteAllText((Join-Path $Out $page.Name), $text)
  foreach ($m in [regex]::Matches($text, 'Source="([a-z]+)\.wasm"')) {
    $name = $m.Groups[1].Value
    $to = Join-Path $Out "$name.wasm"
    Copy-Item (Join-Path $Kit "modules\packs\$name\blobs\sha256\$($digests[$name])") $to -Force
    if ((Get-FileHash $to -Algorithm SHA256).Hash.ToLower() -ne $digests[$name]) { throw "$name.wasm is not what digests.txt says" }
  }
}
Copy-Item (Join-Path $Out '*') $Kit -Force
$sums = Get-ChildItem $Out -File | Sort-Object Name | ForEach-Object { "$((Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower()) *$($_.Name)" }
$sums | Write-Host
[System.IO.File]::WriteAllText((Join-Path $Out 'SHA256SUMS'), (($sums -join "`n") + "`n"))
