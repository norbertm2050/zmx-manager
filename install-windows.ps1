[CmdletBinding()]
param([string] $Distribution)

$ErrorActionPreference = 'Stop'
$wsl = Get-Command wsl.exe -ErrorAction SilentlyContinue
if (-not $wsl) {
    throw 'WSL is required. Install Ubuntu with wsl --install -d Ubuntu and finish setting up your Linux user.'
}

$wslArgs = @()
if ($Distribution) {
    $wslArgs += @('--distribution', $Distribution)
}

# The fixed mktemp template produces a path without shell metacharacters.
$install = 'set -eu; file=$(mktemp /tmp/zmx-manager-install.XXXXXX); trap ''rm -f -- $file'' EXIT; curl -fsSL https://raw.githubusercontent.com/norbertm2050/zmx-manager/main/install.sh -o $file; sh $file'
& $wsl @wslArgs --exec sh -c $install
if ($LASTEXITCODE -ne 0) {
    throw "Installation in WSL failed (exit code $LASTEXITCODE)."
}

& $wsl @wslArgs --exec sh -c 'exec ~/.local/share/zmx-manager/bin/zmx version'
if ($LASTEXITCODE -ne 0) {
    throw "The installed zmx could not start in WSL (exit code $LASTEXITCODE)."
}

Write-Output 'Open the same WSL distribution in Windows Terminal and run zmx-manager help.'
