[CmdletBinding()]
param(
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

$repo = "norbertm2050/zmx-manager"
$asset = "zmx-windows-$assetArch.zip"
$checksumAsset = "$asset.sha256"
$release = Invoke-RestMethod -Headers @{Accept="application/vnd.github+json"} -Uri "https://api.github.com/repos/$repo/releases/tags/$Version"
$assetInfo = $release.assets | Where-Object name -eq $asset
$checksumInfo = $release.assets | Where-Object name -eq $checksumAsset
if (-not $assetInfo -or -not $checksumInfo) { throw "Release assets were not found for $Version and $assetArch." }

$temp = Join-Path ([IO.Path]::GetTempPath()) ("zmx-install-" + [Guid]::NewGuid())
$zip = Join-Path $temp $asset
$checksum = Join-Path $temp $checksumAsset
$extract = Join-Path $temp "extract"
New-Item -ItemType Directory -Force -Path $temp | Out-Null
try {
    Invoke-WebRequest -Headers @{Accept="application/octet-stream"} -Uri $assetInfo.browser_download_url -OutFile $zip
    Invoke-WebRequest -Headers @{Accept="application/octet-stream"} -Uri $checksumInfo.browser_download_url -OutFile $checksum
    $expected = ((Get-Content -Raw $checksum).Trim() -split "\s+")[0].ToLowerInvariant()
    $actual = (Get-FileHash -Algorithm SHA256 $zip).Hash.ToLowerInvariant()
    if ($actual -ne $expected) { throw "SHA-256 verification failed." }
    Expand-Archive -LiteralPath $zip -DestinationPath $extract -Force
    $bin = Join-Path $InstallRoot "bin"
    New-Item -ItemType Directory -Force -Path $bin | Out-Null
    Copy-Item (Join-Path $extract "zmx.exe") (Join-Path $bin "zmx.exe") -Force
    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    $parts = @($userPath -split ";" | Where-Object { $_ -and $_ -ne $bin })
    [Environment]::SetEnvironmentVariable("Path", (($parts + $bin) -join ";"), "User")
    $env:Path = "$bin;$env:Path"
    & (Join-Path $bin "zmx.exe") version
    Write-Output "Installed zmx native Windows ($assetArch) to $bin"
    Write-Output "Open a new PowerShell or CMD window before using zmx."
}
finally {
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $temp
}
