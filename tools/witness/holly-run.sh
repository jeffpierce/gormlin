#!/bin/sh
# One isolated harness run against an already built portable Linux package.
set -eu
pkg=$1
out=$2
export WITNESS_TOOLS="$HOME/gormlin-witness-tools"
export PLAYWRIGHT_BROWSERS_PATH="$HOME/.cache/ms-playwright"
export WITNESS_HOLLY=1
# holly-fs files go inside the app's workspace root (the package directory) when
# HOLLY_FS_IN_WORKSPACE=1, so delete needs no operator approval.
if [ "${HOLLY_FS_IN_WORKSPACE:-}" = 1 ]; then export HOLLY_FS_PARENT="$pkg"; fi
export HOME="$(mktemp -d /tmp/holly-linux-witness-XXXXXX)"
export XDG_CONFIG_HOME="$HOME/config"
export XDG_CACHE_HOME="$HOME/cache"
export XDG_DATA_HOME="$HOME/xdg-data"
# Keep the Go/CEF user's ordinary configuration out of the scratch host.
mkdir -p "$out"
printf '%s\n' "$HOME" > "$out/scratch-home.txt"
sha256sum "$pkg/gormlin" > "$out/sha256.txt"
exec > "$out/witness.log" 2>&1
status=0
node tools/witness/ui-controls.mjs --scenarios "${3:-holly-dag,holly-fs}" --pkg "$pkg" \
    --data-root "$HOME/data-witness" --out "$out" --app-args '--debug=dag,conversation,bridge --log-level=info' || status=$?
# The scratch home is under /tmp, which WSL clears when the distro stops; keep
# the rotated host logs and the Jobs documents with the results.
mkdir -p "$out/scratch"
cp -r "$HOME/data-witness/logs" "$HOME/data-witness/jobs" "$out/scratch/" 2>/dev/null || true
exit $status
