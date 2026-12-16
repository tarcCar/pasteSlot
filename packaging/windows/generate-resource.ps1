[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$version = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'VERSION') -Raw).Trim()
if ($version -notmatch '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$') {
    throw 'VERSION must contain a numeric major.minor.patch version.'
}
$parts = $version.Split('.')
foreach ($part in $parts) {
    if ([decimal]$part -gt 65535) { throw 'Version components must be at most 65535.' }
}
$windres = (Get-Command windres -CommandType Application -ErrorAction Stop).Source
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$output = Join-Path $root 'cmd/pasteslot/resource_windows_amd64.syso'
$temp = Join-Path ([IO.Path]::GetTempPath()) ('pasteslot-resource-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $temp | Out-Null
try {
    $resource = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'pasteslot.rc.in') -Raw).
        Replace('@NUMERIC@', ($parts -join ',') + ',0').Replace('@VERSION@', $version)
    $source = Join-Path $temp 'pasteslot.rc'
    $object = Join-Path $temp 'resource.syso'
    [IO.File]::WriteAllText($source, $resource, [Text.Encoding]::ASCII)
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'pasteslot.ico') -Destination (Join-Path $temp 'pasteslot.ico')
    Push-Location $temp
    try {
        & $windres --target=pe-x86-64 --input pasteslot.rc --output resource.syso --output-format=coff
        if ($LASTEXITCODE -ne 0) { throw "windres failed with exit code $LASTEXITCODE." }
    } finally {
        Pop-Location
    }
    Copy-Item -LiteralPath $object -Destination $output
} finally {
    Remove-Item -LiteralPath $temp -Recurse -Force
}
