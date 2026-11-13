#!/bin/bash
# Ship-blocker measurement: what does the bundled CEF contact on its own?
# usage: tools/cef/callhome.sh LABEL [IDLE_SECONDS] [ROOT_NAME]
#   LABEL      names the output files under callhome-out/
#   IDLE_SECONDS  idle time with one hidden about:blank browser (default 600)
#   ROOT_NAME  throwaway data root under callhome-out/ (default LABEL); reuse
#              a name for the warm run
# Needs the CEF 156 build env (benv156.sh) and the CEF runtime dir below.
set -u
cd "$(dirname "$0")/../.."
LABEL=${1:?label}; IDLE=${2:-600}; RN=${3:-$LABEL}
OUT="$PWD/callhome-out"; mkdir -p "$OUT/$RN"
export GORMLIN_CEF_RELEASE_DIR=${GORMLIN_CEF_RELEASE_DIR:-'C:\Users\someone\projects\gormlin\.claude\worktrees\r4-cefpin\dist\r4-cefpin\cef'}
export CALLHOME_ROOT="$(cygpath -w "$OUT/$RN")" CALLHOME_IDLE_SECONDS=$IDLE
NETLOG="$(cygpath -w "$OUT/$LABEL.netlog.json")"
EXTRA=()
# CALLHOME_NAV=1 also navigates the browser to http://example.test:PORT/ (operator-initiated load)
[ "${CALLHOME_NAV:-}" = 1 ] && EXTRA=("--host-resolver-rules=MAP example.test 127.0.0.1")
cd internal/browser/cef
[ "${CALLHOME_NOBUILD:-}" = 1 ] || go test -c -tags cefcallhome -o "$OUT/callhome.test.exe" . || exit 1
# CALLHOME_VIA_ENV=1 asks for the log the way `gormlin --net-log` does (the
# environment the shim reads) instead of a --log-net-log command-line switch.
NETARG=(--log-net-log="$NETLOG")
[ "${CALLHOME_VIA_ENV:-}" = 1 ] && { NETARG=(); export GORMLIN_BROWSER_NET_LOG="$NETLOG"; }
timeout $((IDLE + 90)) "$OUT/callhome.test.exe" -test.v -test.timeout $((IDLE + 80))s \
  -test.run TestCallHomeIdle "${NETARG[@]}" "${EXTRA[@]}" > "$OUT/$LABEL.out" 2>&1
echo "exit $?" >> "$OUT/$LABEL.out"
cd ../../..
node tools/cef/netlog_hosts.mjs "$OUT/$LABEL.netlog.json" "$OUT/$RN" > "$OUT/$LABEL.hosts.txt"
cat "$OUT/$LABEL.hosts.txt"
