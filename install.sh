#!/bin/sh
set -eu

case "${1:-}" in
    -h|--help|help)
        cat <<'EOF'
Usage: sh install.sh [--system | --prefix DIR] [VERSION]

Install zmx-manager and the latest stable zmx, or specify a zmx version.
Add the printed directory to PATH, then run zmxctl help.
EOF
        exit 0
        ;;
esac

case "$(uname -s)" in
    Darwin) platform=darwin ;;
    Linux) platform=linux ;;
    *) echo "zmx-manager supports Linux and macOS" >&2; exit 1 ;;
esac
case "$(uname -m)" in
    aarch64|arm64) arch=arm64 ;;
    x86_64|amd64) arch=amd64 ;;
    *) echo "zmx-manager supports arm64 and x86_64" >&2; exit 1 ;;
esac

release=v0.1.0
archive="zmx-manager-${platform}-${arch}.tar.gz"
base="https://github.com/norbertm2050/zmx-manager/releases/download/${release}"
temp="$(mktemp -d)"
trap 'rm -rf "$temp"' EXIT
trap 'exit 1' HUP INT TERM

curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 --max-time 90 -o "$temp/$archive" "$base/$archive"
curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 --max-time 90 -o "$temp/$archive.sha256" "$base/$archive.sha256"
(
    cd "$temp"
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum -c "$archive.sha256"
    else
        shasum -a 256 -c "$archive.sha256"
    fi
)
tar -xOzf "$temp/$archive" zmxctl > "$temp/zmxctl"
chmod 0755 "$temp/zmxctl"
"$temp/zmxctl" setup "$@"
