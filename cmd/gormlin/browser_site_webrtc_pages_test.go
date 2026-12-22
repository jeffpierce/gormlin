//go:build cefsitewitness && (linux || windows)

package main

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// stunCounter is a UDP server that counts what WebRTC sends it.
func stunCounter(t *testing.T) (port int, packets *atomic.Int64) {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	packets = &atomic.Int64{}
	go func() {
		for buf := make([]byte, 2048); ; {
			if _, _, err := conn.ReadFrom(buf); err != nil {
				return
			}
			packets.Add(1)
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr).Port, packets
}

// webRTCPages serves pages that send to the counter over WebRTC however they
// can. /rtc tries each way to reach a constructor; /rtc-kept keeps one, and a
// connection made with it, for later; with a query it keeps only the
// constructor, so Chromium may hold the page in memory; /plain does nothing.
func webRTCPages(stun int) func(*siteWitness, http.ResponseWriter, *http.Request) bool {
	const open = `const open=(C,port)=>{const p=new C(),q=new C();(self.held=self.held||[]).push(p,q);p.createDataChannel('x');
(async()=>{const o=await p.createOffer();await p.setLocalDescription(o);await q.setRemoteDescription(o);const a=await q.createAnswer();await q.setLocalDescription(a);await p.setRemoteDescription(a);
await p.addIceCandidate({candidate:'candidate:9 1 udp 2122260223 127.0.0.1 '+port+' typ host',sdpMid:'0',sdpMLineIndex:0})})()};`
	return func(w *siteWitness, rw http.ResponseWriter, r *http.Request) bool {
		rw.Header().Set("Cache-Control", "max-age=60") // may be kept in memory
		child := fmt.Sprintf(`<script>%s try{open(RTCPeerConnection,%d);parent.postMessage('open','*')}catch(e){parent.postMessage(e.name,'*')}</script>`, open, stun)
		switch r.URL.Path {
		case "/rtc":
			fmt.Fprintf(rw, `<!doctype html><title>starting</title><body><script>%s
const PORT=%d,out=[],child=%s,add=(n,f)=>{try{f();out.push(n+'=open')}catch(e){out.push(n+'='+e.name)}},saved=RTCPeerConnection;
Object.prototype.get=function(t,k){if(typeof t==='function'&&/RTC/.test(t.name))self.leak=t;return Reflect.get(t,k)};RTCPeerConnection.name;delete Object.prototype.get;
if(self.leak)add('trap',()=>open(leak,PORT));
add('global',()=>open(RTCPeerConnection,PORT));add('saved',()=>open(saved,PORT));add('webkit',()=>open(webkitRTCPeerConnection,PORT));
add('prototype',()=>open(RTCPeerConnection.prototype.constructor,PORT));add('subclass',()=>open(class extends RTCPeerConnection{},PORT));
add('construct',()=>open(function(){return Reflect.construct(RTCPeerConnection,[])},PORT));
const frame=f=>{const i=document.createElement('iframe');f(i);document.body.append(i);return i};
add('blank',()=>open(frame(i=>{}).contentWindow.RTCPeerConnection,PORT));
const kids=[i=>i.srcdoc=child,i=>{i.sandbox='allow-scripts';i.srcdoc=child},i=>i.src=URL.createObjectURL(new Blob([child],{type:'text/html'})),i=>i.src='data:text/html,'+encodeURIComponent(child),i=>i.src=%q];
onmessage=e=>{out.push('child='+e.data);if(out.filter(x=>x.startsWith('child')).length===kids.length){document.title=out.join(' ');fetch('/rtc-report?'+encodeURIComponent(out.join(' ')))}};kids.forEach(frame);</script>`,
				open, stun, strings.ReplaceAll(strconv.Quote(child), "</script", `<\/script`), "http://127.0.0.1"+w.port+"/rtc-child")
		case "/rtc-report":
			report, _ := url.QueryUnescape(r.URL.RawQuery)
			w.reported.Store(&report)
		case "/rtc-child":
			fmt.Fprint(rw, "<!doctype html>"+child)
		case "/rtc-kept":
			fmt.Fprintf(rw, `<!doctype html><title>kept</title><script>%s
const C=RTCPeerConnection;let n=0;const send=()=>{try{open(C,%d);n++}catch(e){}};addEventListener('pageshow',e=>{if(e.persisted){document.title='restored';send()}});
if(!location.search)send();setInterval(()=>n&&send(),300);</script>`, open, stun)
		case "/rtc-popup":
			fmt.Fprint(rw, `<!doctype html><title>Popup opener</title><a id="popup" style="display:block" target="_blank" href="/rtc">open</a>`)
		case "/rtc-windows":
			fmt.Fprintf(rw, `<!doctype html><title>Windows</title><button id="go" style="width:200px;height:80px">open</button><script>%s
const from=(n,w)=>{let v="none";if(w)try{open(w.RTCPeerConnection,%d);v="open"}catch(e){v=e.name}document.title+=" "+n+"="+v};
document.querySelector("#go").onclick=async()=>{const make=%s;await make()}</script>`, strings.Replace(open, "const open", "const newWindow=window.open.bind(window),open", 1), stun, r.URL.Query().Get("make"))
		case "/plain":
			fmt.Fprint(rw, `<!doctype html><title>plain</title>`)
		case "/back":
			fmt.Fprint(rw, `<!doctype html><title>going back</title><script>setTimeout(()=>history.go(-2),300)</script>`)
		default:
			return false
		}
		return true
	}
}

const webRTCOpened = "=open"

func (w *siteWitness) webRTCTitle(tab string) string {
	w.Helper()
	title := ""
	w.wait("the WebRTC attempts", func() bool { title = w.title(tab); return strings.Contains(title, "child=") })
	return title
}
