#!/bin/bash
# A site by its name on Linux: does it open, and does Chromium still look the name up itself there?
out=$1; mkdir -p "$out"; data=$HOME/w/data; mkdir -p "$data"; printf '{"onboarding": "skipped"}' > "$data/gormlin.json"
bin=$(ls -td $HOME/.cache/gormlin-linux-build-*/package/Gormlin/gormlin 2>/dev/null | head -1); echo "$bin"
Xvfb :77 -screen 0 1440x900x24 -nolisten tcp & sleep 2; export DISPLAY=:77
sudo tcpdump -i any -n -l port 53 > "$out/dns.txt" 2>&1 &
"$bin" --data-root "$data" --net-log "$out/netlog.json" --log-level=info > "$out/stderr.txt" 2>&1 & app=$!
sleep 20
"$bin" --data-root "$data" https://example.com/; sleep 15; import -window root "$out/example.png"
"$bin" --data-root "$data" https://en.wikipedia.org/wiki/Linux; sleep 15; import -window root "$out/wikipedia.png"
kill -TERM $app; sleep 8; cp -R "$data/logs" "$out/logs"
grep -c UDP_CONNECT "$out/netlog.json"
grep -oE '"address":"[^"]*:53"|"disable-features[^"]*' "$out/netlog.json" | sort | uniq -c
grep -iE 'example.com|wikipedia' "$out/dns.txt" | head