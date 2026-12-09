#!/bin/sh
# One isolated p2a-chat-killer run against an already built portable Linux package:
#   sh tools/witness/p2a-run.sh /path/to/package/Gormlin /path/to/witness-output/<label>
# Scratch HOME and data root under /tmp (both names contain "witness"), OS-picked loopback ports, mock model, Xvfb.
set -eu
pkg=$1
out=$2
export WITNESS_TOOLS="$HOME/gormlin-witness-tools"
export PLAYWRIGHT_BROWSERS_PATH="$HOME/.cache/ms-playwright"
# V2: the mock refuses the reply after the Summarize turn's summary, so the meter estimates on the saved summary.
export WITNESS_FAIL_AFTER_SUMMARY=1
export HOME="$(mktemp -d /tmp/p2a-linux-witness-XXXXXX)"
export XDG_CONFIG_HOME="$HOME/config" XDG_CACHE_HOME="$HOME/cache" XDG_DATA_HOME="$HOME/xdg-data"
unset CGO_CPPFLAGS
mkdir -p "$out"
printf '%s\n' "$HOME" > "$out/scratch-home.txt"
sha256sum "$pkg/gormlin" > "$out/sha256.txt"
status=0
node tools/witness/ui-controls.mjs --scenarios p2a-chat-killer --pkg "$pkg" --data-root "$HOME/data-witness" --out "$out" \
    --app-args '--debug=message,conversation,bridge --log-level=info' > "$out/witness.log" 2>&1 || status=$?
node tools/witness/p2a-receipts.mjs "$HOME/data-witness/logs" > "$out/receipts.txt" 2> "$out/receipts-files.txt" || true
mkdir -p "$out/scratch"
cp -r "$HOME/data-witness/logs" "$out/scratch/" 2>/dev/null || true
echo "status=$status" >> "$out/witness.log"
exit $status
