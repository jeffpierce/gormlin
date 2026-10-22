#!/bin/sh

# A transferred source bundle has no .git directory. Its manifest records the
# actual origin commit; the version explicitly identifies the transferred source.
# Never borrow a parent/sibling repository's identity for an extracted folder.
set_build_source_identity() {
    identity_root=$1
    build_version=unknown
    build_commit=unknown
    identity_git_root=$(git -C "$identity_root" rev-parse --show-toplevel 2>/dev/null || true)
    if [ "$identity_git_root" = "$identity_root" ]; then
        build_version=$(git -C "$identity_root" describe --always --dirty 2>/dev/null || printf unknown)
        build_commit=$(git -C "$identity_root" rev-parse --short=12 HEAD 2>/dev/null || printf unknown)
        return
    fi
    identity_manifest="$identity_root/MAC-SOURCE-MANIFEST.txt"
    if [ ! -f "$identity_manifest" ]; then
        return
    fi
    identity_commit=$(sed -n 's/^source_commit=//p' "$identity_manifest" | head -n 1 | tr -d '\r')
    case "$identity_commit" in
        ''|*[!0-9a-fA-F]*) return ;;
    esac
    if [ "${#identity_commit}" -lt 7 ] || [ "${#identity_commit}" -gt 64 ]; then
        return
    fi
    build_commit=$(printf '%s' "$identity_commit" | cut -c 1-12)
    build_version="${build_commit}-source-dirty"
    identity_dirty=$(sed -n 's/^source_dirty=//p' "$identity_manifest" | head -n 1 | tr -d '\r')
    if [ "$identity_dirty" = false ]; then
        build_version="${build_commit}-source"
    fi
}
