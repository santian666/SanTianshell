$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$verPath = Join-Path $root "version.json"
$verObj = Get-Content -Raw -Encoding UTF8 $verPath | ConvertFrom-Json
$ver = ([string]$verObj.version).Trim().TrimStart("v")
if ([string]::IsNullOrWhiteSpace($ver)) {
  throw "version.json 中的 version 不能为空"
}

$utf8NoBom = New-Object System.Text.UTF8Encoding($false)

$wailsPath = Join-Path $root "wails.json"
if (Test-Path $wailsPath) {
  $wailsText = [System.IO.File]::ReadAllText($wailsPath, $utf8NoBom)
  $updatedWails = [regex]::Replace($wailsText, '"productVersion"\s*:\s*"[^"]*"', "`"productVersion`": `"$ver`"")
  if ($updatedWails -ne $wailsText) {
    [System.IO.File]::WriteAllText($wailsPath, $updatedWails, $utf8NoBom)
  }
}

$nshPath = Join-Path $root "build\windows\installer\wails_tools.nsh"
if (Test-Path $nshPath) {
  $nshText = [System.IO.File]::ReadAllText($nshPath, $utf8NoBom)
  $updatedNsh = [regex]::Replace($nshText, '!define INFO_PRODUCTVERSION "[^"]*"', "!define INFO_PRODUCTVERSION `"$ver`"")
  if ($updatedNsh -ne $nshText) {
    [System.IO.File]::WriteAllText($nshPath, $updatedNsh, $utf8NoBom)
  }
}

Write-Output $ver
