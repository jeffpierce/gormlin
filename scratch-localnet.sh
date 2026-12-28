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
sites|webrtc)
  [ "$how" = sites ] || launchctl setenv GORMLIN_SCRATCH_RTC 1
  data=$HOME/w/data; mkdir -p "$data"; printf '{"onboarding": "skipped"}' > "$data/gormlin.json"
  open dist/Gormlin.app --args --data-root "$data" --browser-mock-keychain --log-level=info
  sleep 15
  if [ "$how" = webrtc ]; then
    turn=$(curl -s https://speed.cloudflare.com/turn-creds); echo "$turn" | cut -c1-120
    cat > "$out/webrtc.html" <<X
<title>webrtc</title><pre id=p style="font-size:17px;white-space:pre-wrap"></pre><script>
const turn = $turn;
X
    cat >> "$out/webrtc.html" <<'X'
const say = (t) => p.textContent += t + '\n';
const wait = (ms) => new Promise((r) => setTimeout(r, ms));
const relay = { iceServers: [turn].flat().map((t) => t.iceServers ?? t).flat(), iceTransportPolicy: 'relay' };
const stun = { iceServers: [{ urls: 'stun:stun.l.google.com:19302' }] };
async function pair(name, config) {
  const a = new RTCPeerConnection(config), b = new RTCPeerConnection(config), kinds = new Set();
  let got = 'no message';
  a.onicecandidate = (e) => { if (e.candidate?.candidate) { kinds.add(e.candidate.type + ' ' + e.candidate.address); b.addIceCandidate(e.candidate); } };
  b.onicecandidate = (e) => { if (e.candidate?.candidate) a.addIceCandidate(e.candidate); };
  b.ondatachannel = (e) => e.channel.onmessage = (m) => got = 'message arrived: ' + m.data;
  const c = a.createDataChannel('x'); c.onopen = () => c.send('hello');
  await a.setLocalDescription(); await b.setRemoteDescription(a.localDescription); await b.setLocalDescription(); await a.setRemoteDescription(b.localDescription);
  await wait(10000);
  say(`${name}: ${a.connectionState}, ${got}; addresses told to the page: ${[...kinds].join(', ') || 'none'}`);
  if (name.startsWith('4')) return;
  a.close(); b.close();
}
(async () => {
  try { await pair('1 same page, no server', {}); await pair('2 same page, public address', stun); await pair('3 through a server', relay); } catch (e) { say('error ' + e); }
  const a = new RTCPeerConnection(stun), b = new RTCPeerConnection(stun);
  a.createDataChannel('x'); await a.setLocalDescription(); await b.setRemoteDescription(a.localDescription); await b.setLocalDescription();
  await a.setRemoteDescription(b.localDescription);
  await a.addIceCandidate({ sdpMid: '0', candidate: 'candidate:1 1 udp 2113937151 0b1c2d3e-1111-4222-8333-944455556666.local 50000 typ host' });
  await wait(8000); say('4 the other side sent a .local address: added');
})();
</script>
X
    set -- "$out/webrtc.html"
  else
    set -- https://www.google.com/ https://en.wikipedia.org/wiki/Mac https://github.com/ https://www.youtube.com/ https://discord.com/ https://www.reddit.com/ https://www.nytimes.com/ https://apple.com/
  fi
  n=0
  for at in "$@"; do n=$((n+1)); date "+%H:%M:%S $at"; open -a "$PWD/dist/Gormlin.app" "$at"; sleep 12; screencapture -x "$out/page-$n.png"; done
  for i in 1 2 3 4 5 6 7 8 9; do sleep 12; screencapture -x "$out/later-$i.png"; done
  osascript -e 'tell application "Gormlin" to quit' || pkill -TERM -x gormlin
  sleep 8 ;;
*)
  # three minutes and more: it stays open and is looked at before it is quit
  perl -0pi -e 's|command\(12\) // Q|for i in 1...10 { sleep(10); see("11-wait-\\(i)", ["Board"]) }\ncommand(12) // Q|' tools/witness/mac-window.swift
  data=$HOME/w/data
  swift tools/witness/mac-window.swift dist/Gormlin.app "$data" "$out" > "$out/walk.txt" 2>&1; result=$?
  cat "$out/walk.txt" ;;
esac
kill $sockets; sudo pkill tcpdump; sudo pkill dtrace
cp -R "$data/logs" "$out/logs"
log show --last 9m --info --debug --style compact --predicate 'process == "nehelper" OR process == "UserEventAgent" OR process == "symptomsd" OR eventMessage CONTAINS[c] "local network" OR eventMessage CONTAINS[c] "localnetwork" OR process == "mDNSResponder" OR (processImagePath CONTAINS "Gormlin" AND subsystem BEGINSWITH "com.apple.network") OR (process == "kernel" AND eventMessage CONTAINS[c] "necp")' > "$out/macos-log.txt"
grep -i 'LocalNetwork:' "$out/macos-log.txt" | head -40
echo '--- to the local network, by us'; grep -E 'Gormlin Helper|proc gormlin' "$out/packets.txt" | grep -E 'out\) .* > (192\.168|10\.|172\.|224\.|239\.|255\.|169\.254|ff0|fe80)' | cut -c1-260 | head -40
echo '--- packets by process'
grep -oE 'proc [^,)]*' "$out/packets.txt" | sort | uniq -c | sort -rn | head -30
grep -i gormlin "$out/packets.txt" | cut -c1-260 | head -150
exit $result