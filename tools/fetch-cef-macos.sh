#!/bin/sh
# Fetch the exact Apple Silicon CEF distribution matching the Windows pin.
# Run on the Mac from any directory. SDKs are staged in the per-user artifact cache.
set -eu

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
command -v node >/dev/null 2>&1 || { printf 'Node.js is required to read the canonical CEF pin.\n' >&2; exit 1; }
pin_tool="$repo_root/tools/cef/pin.mjs"
pin() { node "$pin_tool" get "$@"; }
platform='macos-arm64'
destination=$(node "$pin_tool" sdk-cache-path "$platform")
cache_root=$(dirname -- "$destination")
build=$(pin "$platform" artifact)
archive_name=$(pin "$platform" archive)
expected_sha1=$(pin "$platform" checksums.sha1)
expected_sha256=$(pin "$platform" checksums.sha256)
expected_bytes=$(pin "$platform" archiveBytes)
url=$(pin "$platform" url)

for cache_dir in "$HOME/Library" "$HOME/Library/Caches" "$HOME/Library/Caches/Gormlin" "$cache_root"; do
    if [ -e "$cache_dir" ] && { [ -L "$cache_dir" ] || [ ! -d "$cache_dir" ] || [ "$(CDPATH= cd -- "$cache_dir" && pwd -P)" != "$cache_dir" ]; }; then
        printf 'Refusing linked or non-physical CEF SDK cache path: %s\n' "$cache_dir" >&2
        exit 1
    fi
    [ -d "$cache_dir" ] || mkdir "$cache_dir"
done

if [ -f "$destination/.pin" ] && [ "$(cat "$destination/.pin")" = "$build" ] && \
   [ -d "$destination/Release/Chromium Embedded Framework.framework" ]; then
    node "$pin_tool" verify-sdk "$platform" "$destination"
    exit 0
fi
if [ -e "$destination" ]; then
    printf 'CEF destination exists with a different or incomplete pin: %s\n' "$destination" >&2
    exit 1
fi

scratch=$(mktemp -d "$cache_root/.cef-macos.XXXXXX")
trap 'rm -rf -- "$scratch"' EXIT HUP INT TERM
archive="$scratch/$build.tar.bz2"
printf 'Fetching %s\n' "$build"
curl --fail --location --silent --show-error --output "$archive" "$url"
actual_sha1=$(shasum -a 1 "$archive" | awk '{print $1}')
actual_sha256=$(shasum -a 256 "$archive" | awk '{print $1}')
actual_bytes=$(wc -c < "$archive" | tr -d '[:space:]')
if [ "$actual_sha1" != "$expected_sha1" ] || [ "$actual_sha256" != "$expected_sha256" ] || [ "$actual_bytes" != "$expected_bytes" ]; then
    printf 'CEF archive metadata mismatch: expected %s bytes SHA-1 %s SHA-256 %s; got %s bytes SHA-1 %s SHA-256 %s\n' \
        "$expected_bytes" "$expected_sha1" "$expected_sha256" "$actual_bytes" "$actual_sha1" "$actual_sha256" >&2
    exit 1
fi
tar -xjf "$archive" -C "$scratch"
if [ ! -d "$scratch/$build/Release/Chromium Embedded Framework.framework" ] || \
   [ ! -f "$scratch/$build/include/cef_api_versions.h" ] || \
   [ ! -f "$scratch/$build/LICENSE.txt" ] || [ ! -f "$scratch/$build/CREDITS.html" ]; then
    printf 'CEF archive lacked the macOS framework\n' >&2
    exit 1
fi
printf '%s' "$build" > "$scratch/$build/.pin"
printf '%s' "$expected_sha256" > "$scratch/$build/.archive.sha256"
node "$pin_tool" verify-sdk "$platform" "$scratch/$build"
[ ! -e "$destination" ] && [ ! -L "$destination" ] || {
    printf 'CEF destination appeared during staging; refusing overwrite: %s\n' "$destination" >&2
    exit 1
}
mv -- "$scratch/$build" "$destination"
printf 'CEF ready: %s\n' "$destination"
