#!/usr/bin/env bash
# Package the app tools/build-macos.sh just built as the one file a person downloads:
# $RUNNER_TEMP/Gormlin.dmg, holding the app bundle, the usual Applications shortcut and
# the notices that belong beside them. The image is witnessed on the Mac that made it
# before it is offered: verified, mounted read only, the app copied out of the mount,
# the copy checked, and then opened and quit as a person would.
# Run from the clean product checkout after tools/build-macos.sh; takes no parameters.
set -euo pipefail

# tools/buildversion names this build 0.1.3458+61e2e6fd: 3458 commits after tag v0.1.0,
# at commit 61e2e6fd. The release is tagged mac-0.1.3458, which buildversion's v* match
# ignores. GormlinBuildIdentity and --version both report that identity, so the copied
# app must report it too; a build from any other commit fails below instead of shipping.
readonly identity='0.1.3458+61e2e6fd'
readonly platform='macos-arm64'
readonly pin_json="$PWD/tools/cef/pin.json"

mountpoint=''
mounted=false

fail() {
    printf 'package-dmg: %s\n' "$1" >&2
    exit 1
}

# Only the mount this script made is cleaned up; staging, copy and witness folders stay
# for whoever reads the run afterwards.
detach_mount() {
    [ "$mounted" = true ] || return 0
    hdiutil detach "$mountpoint" >/dev/null || printf 'package-dmg: could not detach %s\n' "$mountpoint" >&2
    mounted=false
}
trap detach_mount EXIT

[ "$(uname -s)" = Darwin ] || fail 'this packager requires macOS'
[ "$(uname -m)" = arm64 ] || fail 'this disk image is for Apple Silicon (arm64)'
[ -n "${RUNNER_TEMP:-}" ] || fail 'RUNNER_TEMP is not set'
[ -f "$pin_json" ] || fail "tools/cef/pin.json is missing: $pin_json (run from the product checkout)"
for tool in awk codesign ditto hdiutil lipo node plutil readlink shasum swift wc; do
    command -v "$tool" >/dev/null 2>&1 || fail "required packaging tool is missing: $tool"
done
pin() { node -p "require('$pin_json').$1"; }
minimum_os=$(pin "platforms['$platform'].minimumOS")
cef_license_name=$(pin "platforms['$platform'].notices.license.path")
cef_license_sha=$(pin "platforms['$platform'].notices.license.sha256")
cef_license_bytes=$(pin "platforms['$platform'].notices.license.bytes")
cef_credits_name=$(pin "platforms['$platform'].notices.credits.path")
cef_credits_sha=$(pin "platforms['$platform'].notices.credits.sha256")
cef_credits_bytes=$(pin "platforms['$platform'].notices.credits.bytes")

app='dist/Gormlin.app'
{ [ -d "$app" ] && [ ! -L "$app" ]; } || fail "the built app is missing: $app (run tools/build-macos.sh first)"
[ -f tools/witness/mac-window.swift ] || fail 'tools/witness/mac-window.swift is missing'
[ -f LICENSE ] && [ -s LICENSE ] || fail 'the repository LICENSE is missing'

staging=$(mktemp -d "$RUNNER_TEMP/gormlin-dmg-stage.XXXXXX")
# SHA-256 and image path of every notice, checked again inside the mounted volume so the
# image carries what this checkout and the pin say, not what a later copy happened to hold.
notices="$staging.notices"
: > "$notices"
record() {
    printf '%s\t%s\n' "$(shasum -a 256 "$1" | awk '{print $1}')" "$2" >> "$notices"
}

ditto "$app" "$staging/Gormlin.app"
ln -s /Applications "$staging/Applications"
mkdir -p "$staging/Licenses/cef" "$staging/Licenses/fonts"

# The pinned CEF SDK for this Mac only: a Windows notice set would be the wrong license.
cef_sdk=$(node tools/cef/pin.mjs sdk-cache-path "$platform") \
    || fail "tools/cef/pin.mjs could not name the pinned $platform CEF SDK cache"
[ -n "$cef_sdk" ] && [ -d "$cef_sdk" ] || fail "the pinned CEF SDK is not cached: $cef_sdk"
pin_notice() { # sdk name, expected SHA-256, expected bytes, name in the image
    local source="$cef_sdk/$1" sha bytes
    { [ -f "$source" ] && [ ! -L "$source" ] && [ -s "$source" ]; } || fail "pinned CEF notice is missing: $source"
    sha=$(shasum -a 256 "$source" | awk '{print $1}')
    bytes=$(wc -c < "$source" | tr -d '[:space:]')
    [ "$sha" = "$2" ] || fail "CEF $1 is not the pinned notice: SHA-256 $sha, tools/cef/pin.json says $2"
    [ "$bytes" = "$3" ] || fail "CEF $1 is not the pinned notice: $bytes bytes, tools/cef/pin.json says $3"
    cp -p "$source" "$staging/Licenses/cef/$4"
    record "$source" "Licenses/cef/$4"
}
pin_notice "$cef_license_name" "$cef_license_sha" "$cef_license_bytes" 'LICENSE.txt'
pin_notice "$cef_credits_name" "$cef_credits_sha" "$cef_credits_bytes" 'CREDITS.html'
cp -p LICENSE "$staging/Licenses/LICENSE.txt"
record LICENSE 'Licenses/LICENSE.txt'
font_dir='frontend/public/licenses/fonts'
[ -d "$font_dir" ] || fail "font notices are missing: $font_dir"
font_count=0
for font in "$font_dir"/*; do
    [ -f "$font" ] && [ ! -L "$font" ] || fail "font notice is not a regular file: $font"
    font_name=$(basename -- "$font")
    cp -p "$font" "$staging/Licenses/fonts/$font_name"
    record "$font" "Licenses/fonts/$font_name"
    font_count=$((font_count + 1))
done
[ "$font_count" -gt 0 ] || fail "no font notices in $font_dir"

dmg="$RUNNER_TEMP/Gormlin.dmg"
[ ! -e "$dmg" ] || fail "refusing to replace an existing image: $dmg"
printf 'Creating %s\n' "$dmg"
hdiutil create -volname Gormlin -format UDZO -fs HFS+ -srcfolder "$staging" "$dmg"
hdiutil verify "$dmg"

mountpoint=$(mktemp -d "$RUNNER_TEMP/gormlin-dmg-mount.XXXXXX")
hdiutil attach -readonly -nobrowse -mountpoint "$mountpoint" "$dmg" >/dev/null \
    || fail "could not mount $dmg read only at $mountpoint"
mounted=true
app_in_image="$mountpoint/Gormlin.app"
{ [ -d "$app_in_image" ] && [ ! -L "$app_in_image" ]; } || fail "the image has no app bundle at Gormlin.app"
[ -L "$mountpoint/Applications" ] || fail 'the image has no Applications shortcut'
[ "$(readlink "$mountpoint/Applications")" = /Applications ] \
    || fail "the Applications shortcut points at $(readlink "$mountpoint/Applications"), not /Applications"
while IFS=$'\t' read -r expected_sha image_path; do
    image_file="$mountpoint/$image_path"
    { [ -f "$image_file" ] && [ ! -L "$image_file" ]; } || fail "the image is missing $image_path"
    image_sha=$(shasum -a 256 "$image_file" | awk '{print $1}')
    [ "$image_sha" = "$expected_sha" ] \
        || fail "the image's $image_path is not the one packaged: SHA-256 $image_sha, expected $expected_sha"
done < "$notices"
codesign --verify --deep --strict "$app_in_image"
printf 'Mounted read only: app bundle, Applications shortcut and %s notices verified\n' \
    "$(wc -l < "$notices" | tr -d '[:space:]')"

# Copy the app out of the read-only mount, then let go of it before checking the copy: a
# mounted volume can lend a signature verification context the copy will not have.
copy_root=$(mktemp -d "$RUNNER_TEMP/gormlin-dmg-copy.XXXXXX")
copied_app="$copy_root/Gormlin.app"
ditto "$app_in_image" "$copied_app"
hdiutil detach "$mountpoint" >/dev/null
mounted=false
codesign --verify --deep --strict "$copied_app"
printf 'Signature verified in the image and in the copy\n'

info="$copied_app/Contents/Info.plist"
[ -f "$info" ] || fail "the copied app has no Contents/Info.plist"
got_identity=$(plutil -extract GormlinBuildIdentity raw "$info" 2>/dev/null) \
    || fail 'the copied app has no GormlinBuildIdentity'
[ "$got_identity" = "$identity" ] || fail "the copied app is build $got_identity, not $identity"
got_minimum=$(plutil -extract LSMinimumSystemVersion raw "$info" 2>/dev/null) \
    || fail 'the copied app has no LSMinimumSystemVersion'
[ "$got_minimum" = "$minimum_os" ] || fail "the copied app runs on macOS $got_minimum, not the pinned $minimum_os"
executable="$copied_app/Contents/MacOS/gormlin"
[ -x "$executable" ] || fail "the copied app has no executable: $executable"
got_arch=$(lipo -archs "$executable") || fail 'lipo could not read the copied app'
[ "$got_arch" = arm64 ] || fail "the copied app is $got_arch, not arm64 alone"
reported=$("$executable" --version) || fail 'the copied app could not print its version'
[ "$reported" = "gormlin version $identity" ] \
    || fail "the copied app reports '$reported', not 'gormlin version $identity'"
printf 'Copy verified: identity %s, macOS %s, arm64, --version\n' "$got_identity" "$got_minimum"

# The same witness tools/witness/ci.sh runs: the app's own window, a local page in its
# Browser pane, then Cmd+Q. Synthetic data only, created by the witness in a fresh root.
witness_root=$(mktemp -d "$RUNNER_TEMP/gormlin-dmg-witness.XXXXXX")
freshdata="$witness_root/data"
outdir="$witness_root/out"
mkdir -p "$outdir"
swift tools/witness/mac-window.swift "$copied_app" "$freshdata" "$outdir"

shasum -a 256 "$dmg"
printf 'Size: %s bytes\n' "$(wc -c < "$dmg" | tr -d '[:space:]')"
printf 'Packaged %s\n' "$dmg"
