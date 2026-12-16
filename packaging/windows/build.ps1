[CmdletBinding()]
param(
    [string] $Version,
    [string] $OutputDirectory
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$sourceVersion = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'VERSION') -Raw).Trim()
if ([string]::IsNullOrEmpty($Version)) { $Version = $sourceVersion }
if ($Version -notmatch '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$') {
    throw 'Version must be a numeric major.minor.patch version.'
}
foreach ($part in $Version.Split('.')) {
    if ([decimal]$part -gt 65535) { throw 'Version components must be at most 65535.' }
}
if ($Version -cne $sourceVersion) { throw 'Version must match VERSION and the checked-in resource.' }
if ($env:OS -ne 'Windows_NT') { throw 'Build this package on Windows.' }
if ([string]::IsNullOrEmpty($OutputDirectory)) { $OutputDirectory = Join-Path $root 'dist' }
$OutputDirectory = [IO.Path]::GetFullPath($OutputDirectory)
$archive = Join-Path $OutputDirectory "PasteSlot-$Version-windows-amd64.zip"
if (Test-Path -LiteralPath $archive) { throw "Archive already exists: $archive" }

[IO.Directory]::CreateDirectory($OutputDirectory) | Out-Null
$temp = Join-Path $OutputDirectory ('.pasteslot-build-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $temp | Out-Null
$previousEnvironment = @{}
foreach ($name in @('GOOS', 'GOARCH', 'CGO_ENABLED', 'GOFLAGS')) {
    $previousEnvironment[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}
Push-Location $root
try {
    $commit = (& git rev-parse --short HEAD).Trim()
    if ($LASTEXITCODE -ne 0 -or $commit -notmatch '^[0-9a-f]+$') { throw 'Cannot resolve the Git commit.' }
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    $env:GOFLAGS = ' '
    $time = [DateTime]::UtcNow.ToString("yyyy-MM-ddTHH:mm:ssZ", [Globalization.CultureInfo]::InvariantCulture)
    $flags = "-s -w -H=windowsgui -X=pasteslot/internal/buildinfo.Version=$Version -X=pasteslot/internal/buildinfo.Commit=$commit -X=pasteslot/internal/buildinfo.BuildTime=$time"
    $stage = Join-Path $temp 'files'
    [IO.Directory]::CreateDirectory($stage) | Out-Null
    $exe = Join-Path $stage 'pasteslot.exe'
    & go build -mod=readonly -tags= -trimpath "-ldflags=$flags" -o $exe ./cmd/pasteslot
    if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE." }
    & go run -mod=readonly ./packaging/windows/verify -exe $exe
    if ($LASTEXITCODE -ne 0) { throw 'PE resource verification failed.' }
    $info = [Diagnostics.FileVersionInfo]::GetVersionInfo($exe)
    $numeric = $Version.Split('.')
    if ($info.FileVersion -cne $Version -or $info.ProductVersion -cne $Version -or
        $info.FileMajorPart -ne [int]$numeric[0] -or $info.FileMinorPart -ne [int]$numeric[1] -or
        $info.FileBuildPart -ne [int]$numeric[2] -or $info.FilePrivatePart -ne 0 -or
        $info.ProductMajorPart -ne [int]$numeric[0] -or $info.ProductMinorPart -ne [int]$numeric[1] -or
        $info.ProductBuildPart -ne [int]$numeric[2] -or $info.ProductPrivatePart -ne 0) {
        throw 'Executable version resources do not match VERSION. Regenerate the resource first.'
    }
    $instructions = Join-Path $stage 'README.txt'
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'README.txt') -Destination $instructions
    $notice = Join-Path $PSScriptRoot 'THIRD_PARTY_NOTICES.txt'
    & (Join-Path $PSScriptRoot 'generate-notices.ps1') -Check
    Copy-Item -LiteralPath $notice -Destination (Join-Path $stage 'THIRD_PARTY_NOTICES.txt')
    $zip = Join-Path $temp 'package.zip'
    Compress-Archive -LiteralPath @($exe, $instructions, (Join-Path $stage 'THIRD_PARTY_NOTICES.txt')) -DestinationPath $zip
    # File.Move refuses to replace an existing archive, including one created
    # concurrently after the initial check.
    [IO.File]::Move($zip, $archive)
    Write-Output $archive
} finally {
    Pop-Location
    foreach ($name in $previousEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($name, $previousEnvironment[$name], 'Process')
    }
    Remove-Item -LiteralPath $temp -Recurse -Force
}
