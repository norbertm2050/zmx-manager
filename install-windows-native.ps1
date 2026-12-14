[CmdletBinding()]
param(
    [ValidatePattern('^windows-v[0-9]+\.[0-9]+\.[0-9]+$')]
    [string]$Version = "windows-v0.1.1",
    [string]$InstallRoot = "$env:LOCALAPPDATA\zmx"
)

$ErrorActionPreference = "Stop"
$arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
switch ($arch.ToUpperInvariant()) {
    "AMD64" { $assetArch = "amd64" }
    "ARM64" { $assetArch = "arm64" }
    default { throw "Unsupported Windows architecture: $arch" }
}

$asset = "zmx-windows-$assetArch.zip"
$checksumAsset = "$asset.sha256"
$baseUri = "https://github.com/norbertm2050/zmx-manager/releases/download/$Version"
$bin = [IO.Path]::GetFullPath((Join-Path $InstallRoot "bin"))
if ($bin.Contains(';')) { throw "The installation path cannot contain a semicolon." }

$temp = Join-Path ([IO.Path]::GetTempPath()) ("zmx-install-" + [Guid]::NewGuid())
$zip = Join-Path $temp $asset
$checksum = Join-Path $temp $checksumAsset
$extract = Join-Path $temp "extract"
New-Item -ItemType Directory -Force -Path $temp | Out-Null
try {
    Invoke-WebRequest -UseBasicParsing -Uri "$baseUri/$asset" -OutFile $zip
    Invoke-WebRequest -UseBasicParsing -Uri "$baseUri/$checksumAsset" -OutFile $checksum
    $expected = ((Get-Content -LiteralPath $checksum -Raw).Trim() -split "\s+")[0]
    $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash
    if ($expected -notmatch '^[a-fA-F0-9]{64}$' -or $actual -ne $expected) { throw "SHA-256 verification failed." }
    Expand-Archive -LiteralPath $zip -DestinationPath $extract -Force
    $downloaded = Join-Path $extract "zmx.exe"
    $installed = Join-Path $bin "zmx.exe"
    & $downloaded version
    if ($LASTEXITCODE -ne 0) { throw "The downloaded zmx could not run on this machine." }
    New-Item -ItemType Directory -Force -Path $bin | Out-Null
    if (-not (Test-Path -LiteralPath $installed) -or
            (Get-FileHash -LiteralPath $installed).Hash -ne (Get-FileHash -LiteralPath $downloaded).Hash) {
        $staged = Join-Path $bin (".zmx-" + [Guid]::NewGuid() + ".exe")
        try {
            Copy-Item -LiteralPath $downloaded -Destination $staged
            if (Test-Path -LiteralPath $installed) {
                [IO.File]::Replace($staged, $installed, [NullString]::Value)
            } else {
                [IO.File]::Move($staged, $installed)
            }
        } catch {
            throw "Could not install $installed. If another zmx process is using that file, close it and retry. $($_.Exception.Message)"
        } finally {
            Remove-Item -LiteralPath $staged -Force -ErrorAction SilentlyContinue
        }
    }
    Copy-Item -LiteralPath (Join-Path $extract "ThirdPartyNotices.txt") -Destination $bin -Force
    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    $parts = @($userPath -split ";" | Where-Object { $_ -and $_ -ne $bin })
    $newUserPath = (@($bin) + $parts) -join ";"
    if ($newUserPath -ne $userPath) {
        [Environment]::SetEnvironmentVariable("Path", $newUserPath, "User")
    }
    $env:Path = (@($bin) + @($env:Path -split ";" | Where-Object { $_ -and $_ -ne $bin })) -join ";"
    Write-Output "Installed zmx native Windows ($assetArch) to $bin"
    Write-Output "Run zmx help here, or open a new PowerShell or CMD window."
}
finally {
    Remove-Item -LiteralPath $temp -Recurse -Force -ErrorAction SilentlyContinue
}
