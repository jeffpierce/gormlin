#!/bin/sh
# Records who sends what to the network while the app runs: packets with process names, sockets, Chromium's net log, macOS's log.
how=$1 out=$2
mkdir -p "$out"
sw_vers; scutil --dns | head -5
swiftc scratch-answer.swift -o answer; cp scratch-call.html "$out/call.html"
sudo log config --subsystem com.apple.networkextension --mode level:debug,persist:debug
sudo tcpdump -B 65536 -i pktap,en0 -k INPD -n -tttt -l 'not port 443' > "$out/packets.txt" 2> "$out/packets-err.txt" &
now() { date -u '+%H:%M:%S'; }
pictures() { for i in 1 2 3 4 5; do sleep 12; screencapture -x "$out/$1-$i.png"; done; }
quit() { osascript -e "tell application \"$1\" to quit" || pkill -TERM -x "$1"; for i in 1 2 3 4 5 6 7 8 9 10; do pgrep -x "$1" > /dev/null || break; sleep 1; done; pkill -KILL -x "$1"; sleep 2; }
start() { # name of the run
  data=$HOME/w/$1; mkdir -p "$data"; printf '{"onboarding": "skipped"}' > "$data/gormlin.json"
  open dist/Gormlin.app --args --net-log "$out/$1-netlog.json" --data-root "$data" --browser-mock-keychain --log-level=info; sleep 15
}
call() { # Gormlin on the call page; the answer; the name of the run
  start "$2"; ./answer Gormlin "$1" 5 "$out/$2-before.png"
  echo "$(now) Gormlin opens the call page"; open -a "$PWD/dist/Gormlin.app" "$out/call.html"
  ./answer Gormlin "$1" 45 "$out/$2-asked.png"; pictures "$2"; quit gormlin; cp -R "$data/logs" "$out/$2-logs"
}
chrome="/Applications/Google Chrome.app"
chrome() { # name of the run, more switches
  name=$1; shift
  open -a "$chrome" --args --user-data-dir="$HOME/w/$name" --no-first-run --no-default-browser-check --use-mock-keychain --log-net-log="$out/$name-netlog.json" "$@" "data:text/html,<h1>before</h1>"
  echo "$(now) Chrome starts ($name $*)"
}
sleep 3
result=0
case $how in
call)
  plutil -extract CFBundleShortVersionString raw "$chrome/Contents/Info.plist"; plutil -extract NSLocalNetworkUsageDescription raw "$chrome/Contents/Info.plist"
  # Its own name lookups ask too; without them only the page is left. As ours.
  chrome chrome-call --disable-features=AsyncDns; ./answer "Google Chrome" "Don't Allow" 25 "$out/chrome-call-before.png"
  echo "$(now) Chrome opens the call page"; open -a "$chrome" "$out/call.html"
  ./answer "Google Chrome" "Don't Allow" 45 "$out/chrome-call-asked.png"; pictures chrome-call; quit "Google Chrome"
  call "Don't Allow" gormlin-refused ;;
sites)
  start sites; n=0
  for at in https://www.google.com/ https://en.wikipedia.org/wiki/Mac https://github.com/ https://www.youtube.com/ https://discord.com/ https://www.reddit.com/ https://www.nytimes.com/ https://apple.com/; do
    n=$((n+1)); echo "$(now) $at"; open -a "$PWD/dist/Gormlin.app" "$at"; sleep 12; screencapture -x "$out/page-$n.png"
  done
  ./answer Gormlin "Don't Allow" 80 "$out/sites-end.png"; quit gormlin
  call Allow gormlin-allowed
  chrome chrome-plain; ./answer "Google Chrome" "Don't Allow" 30 "$out/chrome-plain-start.png"
  echo "$(now) Chrome opens a website"; open -a "$chrome" https://example.com/
  ./answer "Google Chrome" "Don't Allow" 30 "$out/chrome-plain-site.png"; screencapture -x "$out/chrome-plain-end.png"; quit "Google Chrome" ;;
walk)
  # three minutes and more: it stays open and is looked at before it is quit
  perl -0pi -e 's|command\(12\) // Q|for i in 1...10 { sleep(10); see("11-wait-\\(i)", ["Board"]) }\ncommand(12) // Q|' tools/witness/mac-window.swift
  swift tools/witness/mac-window.swift dist/Gormlin.app "$HOME/w/data" "$out" > "$out/walk.txt" 2>&1; result=$?
  cut -c1-200 "$out/walk.txt"; cp -R "$HOME/w/data/logs" "$out/logs" ;;
esac
sudo pkill tcpdump
log show --last 15m --info --debug --style compact --predicate 'process == "UserEventAgent" OR process == "UserNotificationCenter" OR process == "mDNSResponder" OR eventMessage CONTAINS[c] "LocalNetwork:"' > "$out/macos-log.txt"
grep 'LocalNetwork: found' "$out/macos-log.txt" | head -60
exit $result