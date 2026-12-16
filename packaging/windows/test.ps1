[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$temp = Join-Path ([IO.Path]::GetTempPath()) ('pasteslot-package-test-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $temp | Out-Null
$build = Join-Path $PSScriptRoot 'build.ps1'
$version = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'VERSION') -Raw).Trim()
$oldPath = $env:PATH
try {
    $output = Join-Path $temp 'output'
    & $build -OutputDirectory $output
    $archive = Join-Path $output "PasteSlot-$version-windows-amd64.zip"
    $hash = (Get-FileHash -LiteralPath $archive).Hash
    $extract = Join-Path $temp 'extracted'
    Expand-Archive -LiteralPath $archive -DestinationPath $extract
    $files = @(Get-ChildItem -LiteralPath $extract -Recurse -File)
    if ($files.Count -ne 3 -or $files.Name -notcontains 'pasteslot.exe' -or
        $files.Name -notcontains 'README.txt' -or $files.Name -notcontains 'THIRD_PARTY_NOTICES.txt') {
        throw 'Unexpected archive contents.'
    }
    $noticeHash = (Get-FileHash -LiteralPath (Join-Path $extract 'THIRD_PARTY_NOTICES.txt')).Hash
    $sourceHash = (Get-FileHash -LiteralPath (Join-Path $PSScriptRoot 'THIRD_PARTY_NOTICES.txt')).Hash
    if ($noticeHash -ne $sourceHash) { throw 'Packaged notices differ from the checked-in file.' }
    $exe = Join-Path $extract 'pasteslot.exe'
    $binary = [Text.Encoding]::ASCII.GetString([IO.File]::ReadAllBytes($exe))
    $commit = (& git -C (Join-Path $PSScriptRoot '../..') rev-parse --short HEAD).Trim()
    if ($LASTEXITCODE -ne 0 -or -not $binary.Contains($commit) -or
        $binary -notmatch '[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z') {
        throw 'Build provenance was not embedded.'
    }
    $info = [Diagnostics.FileVersionInfo]::GetVersionInfo($exe)
    if ($info.FileVersion -cne $version -or $info.ProductVersion -cne $version) {
        throw 'Archive executable has unexpected version metadata.'
    }

    $failed = $false
    try { & $build -Version '../bad' -OutputDirectory $output } catch { $failed = $true }
    if (-not $failed) { throw 'Invalid version was accepted.' }

    $failed = $false
    try { & $build -OutputDirectory $output } catch { $failed = $true }
    if (-not $failed -or (Get-FileHash -LiteralPath $archive).Hash -ne $hash) {
        throw 'An existing archive was not protected.'
    }

    $fakeBin = Join-Path $temp 'fake-bin'
    [IO.Directory]::CreateDirectory($fakeBin) | Out-Null
    [IO.File]::WriteAllText((Join-Path $fakeBin 'go.cmd'), "@exit /b 42`r`n", [Text.Encoding]::ASCII)
    $env:PATH = $fakeBin + [IO.Path]::PathSeparator + $oldPath
    $failedOutput = Join-Path $temp 'failed'
    $failed = $false
    try { & $build -OutputDirectory $failedOutput } catch {
        if ($_.Exception.Message -notmatch 'go build failed with exit code 42') { throw }
        $failed = $true
    }
    if (-not $failed) { throw 'Failed build was accepted.' }
    if (@(Get-ChildItem -LiteralPath $failedOutput -Force).Count -ne 0) {
        throw 'Failed build left partial output.'
    }
    Write-Output 'Windows package checks passed.'
} finally {
    $env:PATH = $oldPath
    Remove-Item -LiteralPath $temp -Recurse -Force
}

# A deliberately failed native command is part of this test.
$global:LASTEXITCODE = 0
