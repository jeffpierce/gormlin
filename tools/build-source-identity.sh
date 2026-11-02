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

# A source manifest (MAC-SOURCE-MANIFEST.txt, written by tools/buildversion
# -manifest on the packaging side) wins over any git history in the folder: a
# `git archive` extraction or a zip may sit in a throwaway repo whose own
# history says nothing about the real version. Without a manifest the version is
# computed from git by tools/buildversion, the one place it is defined. Needs
# $go_bin (or go on PATH) in that case.
set_build_source_identity() {
    identity_root=$1
    identity_manifest="$identity_root/MAC-SOURCE-MANIFEST.txt"
    if [ ! -f "$identity_manifest" ]; then
        identity_git_root=$(git -C "$identity_root" rev-parse --show-toplevel 2>/dev/null || true)
        [ "$identity_git_root" = "$identity_root" ] \
            || identity_fail "$identity_root is not a git checkout root and has no MAC-SOURCE-MANIFEST.txt"
        build_version=$(cd "$identity_root" && "${go_bin:-go}" run ./tools/buildversion) \
            || identity_fail "tools/buildversion failed in $identity_root"
        build_commit=$(git -C "$identity_root" rev-parse --short=12 HEAD) \
            || identity_fail "git rev-parse HEAD failed in $identity_root"
        identity_check_version "$build_version" "tools/buildversion output"
        return
    fi
    identity_commit=$(sed -n 's/^source_commit=//p' "$identity_manifest" | head -n 1 | tr -d '\r')
    case "$identity_commit" in
        ''|*[!0-9a-fA-F]*) identity_fail "source_commit in $identity_manifest is missing or not hex" ;;
    esac
    if [ "${#identity_commit}" -lt 7 ] || [ "${#identity_commit}" -gt 64 ]; then
        identity_fail "source_commit in $identity_manifest is not 7 to 64 hex digits"
    fi
    build_commit=$(printf '%s' "$identity_commit" | cut -c 1-12)
    build_version=$(sed -n 's/^source_version=//p' "$identity_manifest" | head -n 1 | tr -d '\r')
    identity_check_version "$build_version" "source_version in $identity_manifest"
}

identity_check_version() {
    printf '%s' "$1" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+\+[0-9a-f]+(\.dirty)?$' \
        || identity_fail "$2 is missing or not MAJOR.MINOR.PATCH+<commit>[.dirty]: '$1'"
}

# CFBundleShortVersionString allows only integers and dots: the
# MAJOR.MINOR.PATCH part of the build version (0.9.677+30750bc7 -> 0.9.677).
bundle_short_version() {
    printf '%s' "${1%%+*}"
}
