param([Parameter(Mandatory)][string]$Executable)

$ErrorActionPreference = 'Stop'
$temp = Join-Path $env:RUNNER_TEMP ("zmx-install-test-" + [Guid]::NewGuid())
$payload = Join-Path $temp "payload"
$destination = Join-Path $temp "install"
$originalPath = $env:Path
$originalUserPath = [Environment]::GetEnvironmentVariable("Path", "User")
New-Item -ItemType Directory -Path $payload -Force | Out-Null
try {
    Copy-Item -LiteralPath $Executable -Destination (Join-Path $payload 'zmx.exe')
    'test notices' | Set-Content -LiteralPath (Join-Path $payload 'ThirdPartyNotices.txt')
    $archive = Join-Path $temp 'fixture.zip'
    Compress-Archive -Path (Join-Path $payload '*') -DestinationPath $archive
    $digest = (Get-FileHash -LiteralPath $archive).Hash
    $fixtureChecksum = Join-Path $temp 'fixture.zip.sha256'
    ('0' * 64) | Set-Content -LiteralPath $fixtureChecksum
    function Invoke-WebRequest {
        param([switch]$UseBasicParsing, [string]$Uri, [string]$OutFile)
        if ($Uri -match '/zmx-windows-amd64\.zip$') {
            Copy-Item -LiteralPath $archive -Destination $OutFile
        } elseif ($Uri -match '/zmx-windows-amd64\.zip\.sha256$') {
            Copy-Item -LiteralPath $fixtureChecksum -Destination $OutFile
        } else {
            throw "Unexpected asset URL $Uri"
        }
    }
    $installer = [scriptblock]::Create((Get-Content -LiteralPath (Join-Path $PSScriptRoot '../install-windows-native.ps1') -Raw))
    try {
        & $installer -InstallRoot $destination
        throw 'The bad checksum was accepted'
    } catch {
        if ($_.Exception.Message -notmatch 'SHA-256 verification failed') { throw }
    }
    if (Test-Path -LiteralPath $destination) { throw 'The bad download created an installation' }
    "$digest  zmx-windows-amd64.zip" | Set-Content -LiteralPath $fixtureChecksum
    & $installer -InstallRoot $destination
    & $installer -InstallRoot $destination
    $bin = Join-Path $destination 'bin'
    $installed = Join-Path $bin 'zmx.exe'
    Copy-Item -LiteralPath $env:ComSpec -Destination $installed -Force
    & $installer -InstallRoot $destination
    if ((Get-FileHash -LiteralPath $installed).Hash -ne (Get-FileHash -LiteralPath $Executable).Hash) {
        throw 'Expected the existing executable to be replaced'
    }
    if ((Get-Command zmx.exe).Source -ne (Join-Path $bin 'zmx.exe')) { throw 'zmx is not on the current PATH' }
    if (@([Environment]::GetEnvironmentVariable("Path", "User") -split ';' | Where-Object { $_ -eq $bin }).Count -ne 1) {
        throw 'Expected exactly one user PATH entry for zmx'
    }
    if ((zmx.exe version | Out-String) -notmatch '0\.1\.1') { throw 'Unexpected installed zmx version' }
} finally {
    [Environment]::SetEnvironmentVariable("Path", $originalUserPath, "User")
    $env:Path = $originalPath
    Remove-Item -LiteralPath $temp -Recurse -Force -ErrorAction SilentlyContinue
}
