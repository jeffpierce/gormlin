#!/usr/bin/env bash
# Run one packaged build against the scratch Linux browser scenarios.
set -euo pipefail
run="$1"
pkg="$2"
mode="$3"
harness="$(dirname "$0")/ui-controls.mjs"
[[ "$run" = /*witness* && ! -e "$run" ]] || { printf 'Expected a new witness output directory\n' >&2; exit 2; }
mkdir "$run"
run=$(realpath "$run")
mkdir "$run/witness-home" "$run/evidence"
cleanup() {
  for signal in TERM KILL; do
    for entry in /proc/[0-9]*/environ; do
      if { tr '\000' '\n' < "$entry"; } 2>/dev/null | grep -Fxq "HOME=$run/witness-home"; then
        pid=${entry#/proc/}
        kill "-$signal" "${pid%/environ}" 2>/dev/null || true
      fi
    done
    if [[ "$signal" = TERM ]]; then sleep 1; fi
  done
}
trap cleanup EXIT
cd "$pkg"
./gormlin --version > "$run/build-identity.txt"
sha256sum gormlin >> "$run/build-identity.txt"
tar --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner -cf - . | sha256sum >> "$run/build-identity.txt"
cd - >/dev/null
env -u DBUS_SESSION_BUS_ADDRESS -u DISPLAY -u WAYLAND_DISPLAY -u XDG_RUNTIME_DIR -u XDG_CONFIG_HOME -u XDG_DATA_HOME -u XDG_CACHE_HOME \
  HOME="$run/witness-home" NO_AT_BRIDGE=0 WITNESS_NOCDP_MODE="$mode" WITNESS_TOOLS=/home/jeff/gormlin-witness-tools \
  PLAYWRIGHT_BROWSERS_PATH=/home/jeff/.cache/ms-playwright \
  timeout -k 15s 250s dbus-run-session -- node "$harness" --scenarios nocdp --pkg "$pkg" \
  --out "$run/evidence" --data-root "$run/witness-data" --app-args '--debug=browser,bridge --log-level=info' \
  > "$run/witness.log" 2>&1
