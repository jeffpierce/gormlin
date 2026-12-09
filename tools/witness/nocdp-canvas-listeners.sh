#!/usr/bin/env bash
# ADR-0003 check for a running witness build: list every process whose HOME is the
# run's scratch home, its executable and command line, every TCP listener those
# processes own, and whether a listener answers like DevTools (/json/version).
# Processes whose executable is under a package's Gormlin/ directory (the app and
# its CEF helpers) are tagged gormlin; the rest are the harness (node, Playwright's
# Chromium, which itself uses --remote-debugging-pipe, Xvfb, dbus).
# Usage: nocdp-canvas-listeners.sh <scratch HOME>
set -u
home="$1"
pids=()
for entry in /proc/[0-9]*/environ; do
  if { tr '\000' '\n' < "$entry"; } 2>/dev/null | grep -Fxq "HOME=$home"; then
    pid=${entry#/proc/}
    pids+=("${pid%/environ}")
  fi
done
tag() { case "$(readlink "/proc/$1/exe" 2>/dev/null)" in */package/Gormlin/*) echo gormlin ;; *) echo harness ;; esac; }
gormlin=0 flags=0 listeners=0
for pid in "${pids[@]}"; do
  t=$(tag "$pid")
  [ "$t" = gormlin ] && gormlin=$((gormlin + 1))
  cmd=$(tr '\000' ' ' < "/proc/$pid/cmdline" 2>/dev/null)
  printf 'process %s [%s] exe=%s: %s\n' "$pid" "$t" "$(readlink "/proc/$pid/exe" 2>/dev/null)" "${cmd:0:400}"
  if printf '%s' "$cmd" | grep -Eq 'remote-debugging|devtools'; then
    printf 'flag pid %s [%s]: %s\n' "$pid" "$t" "$(printf '%s' "$cmd" | grep -Eo -- '--[a-z-]*(remote-debugging|devtools)[^ ]*' | tr '\n' ' ')"
    [ "$t" = gormlin ] && flags=$((flags + 1))
  fi
done
while read -r line; do
  for pid in "${pids[@]}"; do
    if printf '%s' "$line" | grep -q "pid=$pid,"; then
      t=$(tag "$pid")
      [ "$t" = gormlin ] && listeners=$((listeners + 1))
      addr=$(printf '%s' "$line" | awk '{print $4}')
      body=$(curl -s -m 3 "http://$addr/json/version" | head -c 200 | tr '\n' ' ')
      printf 'listener [%s] %s\n' "$t" "$line"
      printf 'probe [%s] http://%s/json/version -> %s\n' "$t" "$addr" "${body:-<empty>}"
    fi
  done
done < <(ss -ltnpH 2>/dev/null)
printf 'summary gormlin_processes=%s gormlin_devtools_flags=%s gormlin_tcp_listeners=%s all_processes=%s\n' \
  "$gormlin" "$flags" "$listeners" "${#pids[@]}"
