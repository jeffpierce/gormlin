#!/bin/sh
# scratch: one walk, many starts, four at a time as in ci.sh. Full files of every failure and of the first three.
set -eu
walk=$1; count=$2; out=$HOME/starts; mkdir -p "$out/failed" "$out/ok" "$out/work"
one='
n=$1; walk=$2; out=$3; d=$out/work/$n; mkdir -p "$d"
if perl tools/witness/limit.pl 420 node tools/witness/ui-controls.mjs --limit-seconds 300 --scenarios "$walk" --data-root "$HOME/witness-$n" --out "$d" --app-args "--debug=bridge,dag,goals,browser --log-level=info" >"$d/output.txt" 2>&1
then r=ok; else r=FAILED; fi
printf "%s %s | %s\n" "$r" "$n" "$(grep -h "^page: size" "$d/output.txt" | tr "\n" ";")" | tee -a "$out/summary.txt"
grep -h PAGESIZE "$d/gormlin-stderr.log" >"$d/pagesize.txt" || true
rm -rf "$HOME/witness-$n"
if [ $r = FAILED ]; then mv "$d" "$out/failed/$n"
elif [ "$n" -le 3 ]; then mv "$d" "$out/ok/$n"
else mkdir -p "$out/ok/$n"; cp "$d/pagesize.txt" "$d/output.txt" "$out/ok/$n/"; rm -rf "$d"
fi'
seq 1 "$count" | xargs -P 7 -I "{}" sh -c "$one" one "{}" "$walk" "$out"
rmdir "$out/work" || true
echo "ok: $(grep -c "^ok" "$out/summary.txt" || true)  failed: $(grep -c "^FAILED" "$out/summary.txt" || true)"
! grep -q "^FAILED" "$out/summary.txt"
