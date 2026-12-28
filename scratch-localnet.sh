#!/bin/sh
# Records who sends what to the network while the app runs: packets with process names, sockets, Chromium's net log, macOS's log.
how=$1 out=$2
mkdir -p "$out"
sw_vers; csrutil status; ifconfig en0; scutil --dns | head -30; netstat -rnf inet | head -20
{ ifconfig; scutil --dns; netstat -rn; } > "$out/network.txt"
launchctl setenv GORMLIN_BROWSER_NET_LOG "$out/netlog.json"
sudo log config --subsystem com.apple.networkextension --mode level:debug,persist:debug
sudo tcpdump -i pktap,en0 -k INPD -n -tttt -l > "$out/packets.txt" 2> "$out/packets-err.txt" &
( while :; do date '+== %H:%M:%S'; sudo lsof -nP -i | grep -i gormlin; sleep 1; done ) > "$out/sockets.txt" 2>&1 &
sockets=$!
if [ "$how" = stacks ]; then
  sudo dtrace -x ustackframes=60 -q -n '
    syscall::connect*:entry,syscall::sendto*:entry,syscall::sendmsg*:entry /execname == "gormlin" || strstr(execname, "Gormlin") != NULL/
    { this->fam = 0; printf("\n%Y %s %d %s fd=%d\n", walltimestamp, execname, pid, probefunc, (int)arg0); }
    syscall::connect*:entry /execname == "gormlin" || strstr(execname, "Gormlin") != NULL/
    { this->a = (uint8_t *)copyin(arg1, 16); printf("fam=%d port=%d addr=%d.%d.%d.%d", this->a[1], this->a[2]*256+this->a[3], this->a[4], this->a[5], this->a[6], this->a[7]); ustack(); }' > "$out/stacks.txt" 2>&1 &
fi
sleep 3
result=0
case $how in
idle)
  data=$HOME/w/data; mkdir -p "$data"; printf '{"onboarding": "skipped"}' > "$data/gormlin.json"
  open dist/Gormlin.app --args --data-root "$data" --browser-mock-keychain --log-level=info
  for i in 1 2 3 4 5 6 7 8 9; do sleep 20; screencapture -x "$out/idle-$i.png"; done
  osascript -e 'tell application "Gormlin" to quit' || pkill -TERM -x gormlin
  sleep 8 ;;
*)
  data=$HOME/w/data
  swift tools/witness/mac-window.swift dist/Gormlin.app "$data" "$out" > "$out/walk.txt" 2>&1; result=$?
  cat "$out/walk.txt" ;;
esac
kill $sockets; sudo pkill tcpdump; sudo pkill dtrace
cp -R "$data/logs" "$out/logs"
log show --last 9m --info --debug --style compact --predicate 'process == "nehelper" OR process == "UserEventAgent" OR process == "symptomsd" OR eventMessage CONTAINS[c] "local network" OR eventMessage CONTAINS[c] "localnetwork" OR process == "mDNSResponder" OR (processImagePath CONTAINS "Gormlin" AND subsystem BEGINSWITH "com.apple.network") OR (process == "kernel" AND eventMessage CONTAINS[c] "necp")' > "$out/macos-log.txt"
grep -i 'LocalNetwork:' "$out/macos-log.txt" | head -40
echo '--- packets by process'
grep -oE 'proc [^,)]*' "$out/packets.txt" | sort | uniq -c | sort -rn | head -30
grep -i gormlin "$out/packets.txt" | cut -c1-260 | head -150
exit $result