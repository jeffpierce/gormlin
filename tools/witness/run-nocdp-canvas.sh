#!/usr/bin/env bash
# Run one packaged build against the page canvas witness (nocdp-canvas.mjs).
# Usage: run-nocdp-canvas.sh <new /..witness.. output dir> <package dir> [cases, default c1,c2,c3,c4,c5]
set -euo pipefail
run="$1"
pkg="$2"
cases="${3:-c1,c2,c3,c4,c5}"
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
rc=0
env -u DBUS_SESSION_BUS_ADDRESS -u DISPLAY -u WAYLAND_DISPLAY -u XDG_RUNTIME_DIR -u XDG_CONFIG_HOME -u XDG_DATA_HOME -u XDG_CACHE_HOME \
  HOME="$run/witness-home" NO_AT_BRIDGE=0 WITNESS_NOCDP_MODE=canvas WITNESS_CANVAS_CASES="$cases" \
  WITNESS_TOOLS=/home/jeff/gormlin-witness-tools PLAYWRIGHT_BROWSERS_PATH=/home/jeff/.cache/ms-playwright \
  timeout -k 15s 1500s dbus-run-session -- node "$harness" --scenarios nocdp-canvas --pkg "$pkg" \
  --out "$run/evidence" --data-root "$run/witness-data" --app-args '--debug=browser,bridge --log-level=info' \
  > "$run/witness.log" 2>&1 || rc=$?
printf 'harness exit %s\n' "$rc" >> "$run/witness.log"
# The host rotates its jsonl log into .gz segments during a long run; keep every segment.
cp -r "$run/witness-data/logs" "$run/evidence/host-logs" 2>/dev/null || true
python3 "$(dirname "$0")/nocdp-canvas-report.py" "$run/evidence" > /dev/null || printf 'canvas report failed\n' >> "$run/witness.log"
grep -aE 'double free|free\(\)|SIGSEGV|Segmentation|Check failed|FATAL|renderer.*(crash|gone)' "$run/evidence/gormlin-stderr.log" \
  > "$run/stderr-crash-grep.txt" || true
exit "$rc"
