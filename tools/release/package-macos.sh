#!/bin/sh
# Package an already-built Apple Silicon app bundle with its required notices.
# Notices stay beside the sealed app in the ZIP; this does not publish or select a URL.
set -eu

usage() {
    printf 'Usage: %s APP_BUNDLE APP_LICENSE CEF_DISTRIBUTION_LICENSE OUTPUT_PARENT CEF_DISTRIBUTION_CREDITS\n' "$0" >&2
    exit 2
}

[ "$#" -eq 5 ] || usage
app_arg=$1
app_license_arg=$2
cef_license_arg=$3
output_parent_arg=$4
cef_credits_arg=${5-}
repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
pin_tool="$repo_root/tools/cef/pin.mjs"
pin() { node "$pin_tool" get "$@"; }
cef_platform='macos-arm64'
cef_artifact=$(pin "$cef_platform" artifact)
cef_version=$(pin cefVersion)
chromium_version=$(pin chromiumVersion)
cef_api_version=$(pin apiVersion)
minimum_macos=$(pin "$cef_platform" minimumOS)
cef_license_expected=$(pin "$cef_platform" notices.license.sha256)
cef_license_bytes_expected=$(pin "$cef_platform" notices.license.bytes)
cef_credits_expected=$(pin "$cef_platform" notices.credits.sha256)
cef_credits_bytes_expected=$(pin "$cef_platform" notices.credits.bytes)
case "$app_arg" in
    /*) ;;
    *) app_arg="$PWD/$app_arg" ;;
esac
[ -d "$app_arg" ] && [ ! -L "$app_arg" ] || {
    printf 'Built app bundle is missing or linked: %s\n' "$app_arg" >&2
    exit 1
}
app_parent=$(CDPATH= cd -- "$(dirname -- "$app_arg")" && pwd)
app="$app_parent/$(basename -- "$app_arg")"
case "$app_license_arg" in
    /*) ;;
    *) app_license_arg="$PWD/$app_license_arg" ;;
esac
case "$cef_license_arg" in
    /*) ;;
    *) cef_license_arg="$PWD/$cef_license_arg" ;;
esac
[ -f "$app_license_arg" ] && [ ! -L "$app_license_arg" ] && [ -s "$app_license_arg" ] || {
    printf 'Application license must be a nonempty regular file: %s\n' "$app_license_arg" >&2
    exit 1
}
[ -f "$cef_license_arg" ] && [ ! -L "$cef_license_arg" ] && [ -s "$cef_license_arg" ] || {
    printf 'Pinned CEF distribution license must be a nonempty regular file: %s\n' "$cef_license_arg" >&2
    exit 1
}
app_license=$(CDPATH= cd -- "$(dirname -- "$app_license_arg")" && pwd)/$(basename -- "$app_license_arg")
cef_license=$(CDPATH= cd -- "$(dirname -- "$cef_license_arg")" && pwd)/$(basename -- "$cef_license_arg")
case "$cef_credits_arg" in
    /*) ;;
    *) cef_credits_arg="$PWD/$cef_credits_arg" ;;
esac
[ -f "$cef_credits_arg" ] && [ ! -L "$cef_credits_arg" ] && [ -s "$cef_credits_arg" ] || {
    printf 'CEF distribution credits must be a nonempty regular file: %s\n' "$cef_credits_arg" >&2
    exit 1
}
[ "$(basename -- "$cef_credits_arg")" = CREDITS.html ] || {
    printf 'CEF distribution credits source must be named CREDITS.html: %s\n' "$cef_credits_arg" >&2
    exit 1
}
cef_credits=$(CDPATH= cd -- "$(dirname -- "$cef_credits_arg")" && pwd)/$(basename -- "$cef_credits_arg")
info="$app/Contents/Info.plist"
[ -f "$info" ] || {
    printf 'Built app bundle has no Info.plist: %s\n' "$app" >&2
    exit 1
}
case "$output_parent_arg" in
    /*) ;;
    *) output_parent_arg="$PWD/$output_parent_arg" ;;
esac
[ -d "$(dirname -- "$output_parent_arg")" ] && [ ! -L "$(dirname -- "$output_parent_arg")" ] || {
    printf 'Output parent must be an existing physical directory: %s\n' "$output_parent_arg" >&2
    exit 1
}
output_parent=$(CDPATH= cd -- "$(dirname -- "$output_parent_arg")" && pwd)
output_root="$output_parent/$(basename -- "$output_parent_arg")"
[ ! -L "$output_root" ] || {
    printf 'Refusing linked package output directory: %s\n' "$output_root" >&2
    exit 1
}

for tool in ditto plutil shasum codesign node; do
    command -v "$tool" >/dev/null 2>&1 || {
        printf 'Required packaging tool is missing: %s\n' "$tool" >&2
        exit 1
    }
done
[ "$(uname -s)" = Darwin ] || {
    printf 'This packager requires macOS.\n' >&2
    exit 1
}
[ "$(uname -m)" = arm64 ] || {
    printf 'This package is for Apple Silicon (arm64).\n' >&2
    exit 1
}
plutil -lint "$info" >/dev/null
bundle_id=$(plutil -extract CFBundleIdentifier raw "$info")
bundle_version=$(plutil -extract CFBundleShortVersionString raw "$info")
app_minimum=$(plutil -extract LSMinimumSystemVersion raw "$info")
if [ "$app_minimum" != "$minimum_macos" ]; then
    printf 'App minimum macOS %s does not match pinned CEF minimum %s.\n' "$app_minimum" "$minimum_macos" >&2
    exit 1
fi
version=$bundle_version
case "$version" in
    ''|*[!0-9A-Za-z.+-]*|.*|*-|*..*)
        printf 'Invalid CFBundleShortVersionString: %s\n' "$version" >&2
        exit 1
        ;;
esac
# build-macos.sh stamps GormlinBuildIdentity (the --version identity; the
# numeric CFBundleVersion is the build time). Packaging a second build of the
# same release version gets its own directory instead of refusing, and the
# manifest records which build the archive holds.
if ! bundle_build=$(plutil -extract GormlinBuildIdentity raw "$info" 2>/dev/null); then
    printf 'GormlinBuildIdentity is missing from %s; build the app with tools/build-macos.sh.\n' "$info" >&2
    exit 1
fi
case "$bundle_build" in
    ''|*[!0-9A-Za-z.+_-]*)
        printf 'Invalid GormlinBuildIdentity: %s\n' "$bundle_build" >&2
        exit 1
        ;;
esac
output="$output_root/Gormlin-$version-macos-arm64-$bundle_build"
[ "$bundle_id" = com.spectrumgamecreations.gormlin ] || {
    printf 'Unexpected bundle identifier: %s\n' "$bundle_id" >&2
    exit 1
}
[ "$bundle_version" = "$version" ] || {
    printf 'Requested version %s does not match built bundle version %s.\n' "$version" "$bundle_version" >&2
    exit 1
}
codesign --verify --deep --strict "$app"

[ ! -e "$output" ] && [ ! -L "$output" ] || {
    printf 'Refusing to replace existing package directory: %s\n' "$output" >&2
    exit 1
}
if [ ! -d "$output_root" ]; then
    mkdir "$output_root"
fi
stage=$(mktemp -d "$output_root/.Gormlin-$version.XXXXXX")
cleanup() {
    rm -rf -- "$stage"
}
trap cleanup EXIT HUP INT TERM
archive="$stage/Gormlin-$version-macos-arm64.zip"
payload="$stage/payload"
mkdir -p "$payload/licenses/cef"
ditto "$app" "$payload/Gormlin.app"
cp -p "$app_license" "$payload/LICENSE.txt"
cp -p "$cef_license" "$payload/licenses/cef/LICENSE.txt"
if [ -n "$cef_credits" ]; then
    cp -p "$cef_credits" "$payload/licenses/cef/CREDITS.html"
fi
app_license_sha=$(shasum -a 256 "$app_license" | awk '{print $1}')
cef_license_sha=$(shasum -a 256 "$cef_license" | awk '{print $1}')
cef_credits_sha=$(shasum -a 256 "$cef_credits" | awk '{print $1}')
case "$app_license_sha:$cef_license_sha" in *[!0-9a-f:]*) printf 'Could not compute license SHA-256.\n' >&2; exit 1 ;; esac
[ "${#app_license_sha}" -eq 64 ] && [ "${#cef_license_sha}" -eq 64 ] || {
    printf 'Could not compute license SHA-256.\n' >&2
    exit 1
}
app_license_bytes=$(wc -c < "$app_license" | tr -d '[:space:]')
cef_license_bytes=$(wc -c < "$cef_license" | tr -d '[:space:]')
cef_credits_bytes=$(wc -c < "$cef_credits" | tr -d '[:space:]')
[ "$cef_license_sha" = "$cef_license_expected" ] && [ "$cef_license_bytes" = "$cef_license_bytes_expected" ] || {
    printf 'CEF LICENSE.txt does not match tools/cef/pin.json.\n' >&2
    exit 1
}
[ "$cef_credits_sha" = "$cef_credits_expected" ] && [ "$cef_credits_bytes" = "$cef_credits_bytes_expected" ] || {
    printf 'CEF CREDITS.html does not match tools/cef/pin.json.\n' >&2
    exit 1
}
ditto -c -k --sequesterRsrc "$payload" "$archive"
codesign --verify --deep --strict --verbose=2 "$app"
digest=$(shasum -a 256 "$archive" | awk '{print $1}')
case "$digest" in ''|*[!0-9a-f]*) printf 'Could not compute SHA-256.\n' >&2; exit 1 ;; esac
[ "${#digest}" -eq 64 ] || { printf 'Could not compute SHA-256.\n' >&2; exit 1; }
mkdir "$stage/verify"
ditto -x -k "$archive" "$stage/verify"
unpacked="$stage/verify/Gormlin.app"
[ -f "$unpacked/Contents/Info.plist" ] && [ -x "$unpacked/Contents/MacOS/gormlin" ] || {
    printf 'Packaged archive is missing the expected app contents.\n' >&2
    exit 1
}
unpacked_id=$(plutil -extract CFBundleIdentifier raw "$unpacked/Contents/Info.plist")
unpacked_version=$(plutil -extract CFBundleShortVersionString raw "$unpacked/Contents/Info.plist")
[ "$unpacked_id" = "$bundle_id" ] && [ "$unpacked_version" = "$version" ] || {
    printf 'Packaged archive metadata does not match the source app.\n' >&2
    exit 1
}
codesign --verify --deep --strict "$unpacked"
[ -f "$stage/verify/LICENSE.txt" ] && cmp -s "$app_license" "$stage/verify/LICENSE.txt" || {
    printf 'Packaged application license bytes do not match the supplied source.\n' >&2
    exit 1
}
[ -f "$stage/verify/licenses/cef/LICENSE.txt" ] && cmp -s "$cef_license" "$stage/verify/licenses/cef/LICENSE.txt" || {
    printf 'Packaged CEF license bytes do not match the supplied pinned distribution source.\n' >&2
    exit 1
}
[ -f "$stage/verify/licenses/cef/CREDITS.html" ] && cmp -s "$cef_credits" "$stage/verify/licenses/cef/CREDITS.html" || {
    printf 'Packaged CEF credits bytes do not match the supplied distribution source.\n' >&2
    exit 1
}
printf '{\n  "version": "%s",\n  "buildVersion": "%s",\n  "platform": "macos-arm64",\n  "artifact": "%s",\n  "sha256": "%s",\n  "cefArtifact": "%s",\n  "cefVersion": "%s",\n  "chromiumVersion": "%s",\n  "cefApiVersion": %s,\n  "minimumOS": "%s",\n  "qualification": "%s",\n  "licenses": [\n    {"path": "LICENSE.txt", "sha256": "%s", "bytes": %s},\n    {"path": "licenses/cef/LICENSE.txt", "sha256": "%s", "bytes": %s},\n    {"path": "licenses/cef/CREDITS.html", "sha256": "%s", "bytes": %s}\n  ]\n}\n' \
    "$version" "$bundle_build" "Gormlin-$version-macos-arm64.zip" "$digest" "$cef_artifact" "$cef_version" "$chromium_version" \
    "$cef_api_version" "$minimum_macos" "$(pin qualification.status)" \
    "$app_license_sha" "$app_license_bytes" "$cef_license_sha" "$cef_license_bytes" \
    "$cef_credits_sha" "$cef_credits_bytes" > "$stage/manifest.json"
rm -rf -- "$stage/verify"
mv -- "$stage" "$output"
trap - EXIT HUP INT TERM
printf 'Package: %s\n' "$output/Gormlin-$version-macos-arm64.zip"
printf 'Manifest: %s\n' "$output/manifest.json"
printf 'SHA-256: %s\n' "$digest"
