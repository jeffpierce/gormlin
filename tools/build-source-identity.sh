#!/bin/sh

# A transferred source bundle has no .git directory. Its manifest records the
# actual origin commit; the version explicitly identifies the transferred source.
# Never borrow a parent/sibling repository's identity for an extracted folder.
# There is no "unknown" stamp: when neither git nor the manifest yields an
# identity this prints the cause and exits the calling build.
identity_fail() {
    printf 'Cannot stamp the build: %s\n' "$1" >&2
    exit 1
}

set_build_source_identity() {
    identity_root=$1
    identity_git_root=$(git -C "$identity_root" rev-parse --show-toplevel 2>/dev/null || true)
    if [ "$identity_git_root" = "$identity_root" ]; then
        build_version=$(git -C "$identity_root" describe --always --dirty) \
            || identity_fail "git describe failed in $identity_root"
        build_commit=$(git -C "$identity_root" rev-parse --short=12 HEAD) \
            || identity_fail "git rev-parse HEAD failed in $identity_root"
        return
    fi
    identity_manifest="$identity_root/MAC-SOURCE-MANIFEST.txt"
    [ -f "$identity_manifest" ] \
        || identity_fail "$identity_root is not a git checkout root and has no MAC-SOURCE-MANIFEST.txt"
    identity_commit=$(sed -n 's/^source_commit=//p' "$identity_manifest" | head -n 1 | tr -d '\r')
    case "$identity_commit" in
        ''|*[!0-9a-fA-F]*) identity_fail "source_commit in $identity_manifest is missing or not hex" ;;
    esac
    if [ "${#identity_commit}" -lt 7 ] || [ "${#identity_commit}" -gt 64 ]; then
        identity_fail "source_commit in $identity_manifest is not 7 to 64 hex digits"
    fi
    build_commit=$(printf '%s' "$identity_commit" | cut -c 1-12)
    # The package carries the git describe string taken where the git history
    # lives, so a transferred build reports exactly what a checkout build does.
    identity_describe=$(sed -n 's/^source_version=//p' "$identity_manifest" | head -n 1 | tr -d '\r')
    case "$identity_describe" in
        '') ;;
        *[!0-9A-Za-z.+_-]*) identity_fail "source_version in $identity_manifest has characters outside 0-9A-Za-z.+_-" ;;
        *) build_version=$identity_describe; return ;;
    esac
    build_version="${build_commit}-source-dirty"
    identity_dirty=$(sed -n 's/^source_dirty=//p' "$identity_manifest" | head -n 1 | tr -d '\r')
    if [ "$identity_dirty" = false ]; then
        build_version="${build_commit}-source"
    fi
}

# CFBundleShortVersionString allows only integers and dots. Print the numeric
# part of the leading v* tag in a git describe string (v0.9.1-3-gabc -> 0.9.1),
# or nothing when the string does not start with a version tag.
bundle_short_version() {
    printf '%s' "$1" | sed -n 's/^v\([0-9][0-9]*\(\.[0-9][0-9]*\)\{0,2\}\).*/\1/p'
}
