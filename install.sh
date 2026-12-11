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

repo=https://api.github.com/repos/norbertm2050/zmx-manager
archive="zmx-manager-${platform}-${arch}.tar.gz"
temp="$(mktemp -d)"
trap 'rm -rf "$temp"' EXIT
trap 'exit 1' HUP INT TERM

download() {
    curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 --connect-timeout 10 --max-time 90 "$@"
}

release_asset() {
    grep -oE '"(url|name)"[[:space:]]*:[[:space:]]*"[^"]*"' "$temp/release.json" |
    awk -F '"' -v name="$1" -v prefix="$repo/releases/assets/" '
        $2 == "url" && index($4, prefix) == 1 && substr($4, length(prefix) + 1) ~ /^[0-9]+$/ { url = $4 }
        $2 == "name" && $4 == name { print url; exit }
    '
}

download_api_assets() {
    download "$repo/releases/latest" -o "$temp/release.json" || return 1
    archive_url="$(release_asset "$archive")"
    checksum_url="$(release_asset "$archive.sha256")"
    [ -n "$archive_url" ] && [ -n "$checksum_url" ] || return 1
    download -H 'Accept: application/octet-stream' -o "$temp/$archive" "$archive_url" &&
        download -H 'Accept: application/octet-stream' -o "$temp/$archive.sha256" "$checksum_url"
}

verify() (
    cd "$temp"
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum -c "$archive.sha256"
    else
        shasum -a 256 -c "$archive.sha256"
    fi
)

if ! download_api_assets 2>/dev/null || ! verify 2>/dev/null; then
    base=https://github.com/norbertm2050/zmx-manager
    latest="$(download -o /dev/null -w '%{url_effective}' "$base/releases/latest")"
    release="${latest#"$base/releases/tag/"}"
    case "$release" in
        *[!v0-9.]*|'') echo "Could not find the latest zmx-manager release" >&2; exit 1 ;;
    esac
    download -o "$temp/$archive" "$base/releases/download/$release/$archive"
    download -o "$temp/$archive.sha256" "$base/releases/download/$release/$archive.sha256"
    verify
fi
if ! tar -xOzf "$temp/$archive" zmx-manager > "$temp/zmx-manager" 2>"$temp/tar.log"; then
    cat "$temp/tar.log" >&2
    exit 1
fi
chmod 0755 "$temp/zmx-manager"
"$temp/zmx-manager" setup "$@"
