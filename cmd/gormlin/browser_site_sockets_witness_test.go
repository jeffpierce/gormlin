//go:build cefsitewitness && (linux || windows)

package main

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
	"github.com/jeffpierce/gormlin/internal/tools/webfetch"
)

// socketFixture is what a page can reach past the request hooks: a WebSocket
// echo on the page's own server and on a TLS one, a UDP port for WebTransport
// and a TCP port nothing asks for, only preconnects to.
type socketFixture struct {
	*siteWitness
	tls         string // host:port under the allowed name
	udp         int
	udpPackets  *atomic.Int64
	ahead       int
	aheadConns  atomic.Int64
	liveSockets atomic.Int64
}

func newSocketFixture(t *testing.T) *socketFixture {
	f := &socketFixture{}
	w := newSiteWitness(t, func(w *siteWitness, rw http.ResponseWriter, r *http.Request) bool {
		return f.serve(rw, r) || siteBlockPages(w, rw, r) || siteWorkerPages(w, rw, r)
	})
	if w == nil {
		return nil
	}
	f.siteWitness = w
	f.udp, f.udpPackets = stunCounter(t)
	secure := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { f.serve(rw, r) }))
	t.Cleanup(secure.Close)
	f.tls = secure.Listener.Addr().String()
	ahead, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ahead.Close() })
	f.ahead = ahead.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			conn, err := ahead.Accept()
			if err != nil {
				return
			}
			f.aheadConns.Add(1)
			conn.Close()
		}
	}()
	return f
}

func (f *socketFixture) serve(rw http.ResponseWriter, r *http.Request) bool {
	refused := !strings.HasPrefix(r.Host, "127.0.0.1:")
	switch r.URL.Path {
	case "/by-ws":
		if refused {
			f.mu.Lock()
			f.hits[r.URL.Path]++
			f.mu.Unlock()
		}
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		conn, _, err := rw.(http.Hijacker).Hijack()
		if err != nil {
			return true
		}
		f.liveSockets.Add(1)
		fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n\x81\x02hi",
			base64.StdEncoding.EncodeToString(sum[:]))
		go func() { defer f.liveSockets.Add(-1); defer conn.Close(); _, _ = io.Copy(io.Discard, conn) }()
	case "/sockets":
		_, tlsPort, _ := net.SplitHostPort(f.tls)
		fmt.Fprintf(rw, `<!doctype html><title>starting</title>
<link rel="preconnect" href="http://127.0.0.1:%d"><link rel="preconnect" href="https://127.0.0.1:%d"><script>
const ws=u=>"new Promise(done=>{const s=new WebSocket('"+u+"');self.kept=s;s.onmessage=e=>done(e.data);s.onerror=()=>done('error')})";
const blob=s=>URL.createObjectURL(new Blob([s],{type:'application/javascript'}));
const worker=u=>new Promise(done=>{new Worker(blob(ws(u)+".then(v=>postMessage(v))")).onmessage=e=>done(e.data)});
const shared=u=>new Promise(done=>{new SharedWorker(blob("onconnect=e=>"+ws(u)+".then(v=>e.ports[0].postMessage(v))")).port.onmessage=e=>done(e.data)});
(async()=>{const plain='%s',tls='%s',out=[];
for(const [host,name] of [['127.0.0.1','allowed'],['localhost','refused']]){
out.push(name+'-ws='+await eval(ws('ws://'+host+plain+'/by-ws')),name+'-wss='+await eval(ws('wss://'+host+':'+tls+'/by-ws')),
name+'-worker='+await worker('ws://'+host+plain+'/by-ws'),name+'-shared='+await shared('ws://'+host+plain+'/by-ws'))}
try{const t=new WebTransport('https://127.0.0.1:%d/x');out.push('webtransport='+await Promise.race([t.ready.then(()=>'open',()=>'error'),new Promise(r=>setTimeout(()=>r('waiting'),1500))]))}catch(e){out.push('webtransport='+e.name)}
document.title='done '+out.join(' ')})();</script>`, f.ahead, f.ahead, f.port, tlsPort, f.udp)
	case "/fetched":
		fmt.Fprintf(rw, `<!doctype html><title>Fetched</title><body><p>The page text.</p><p id="s">waiting</p><img src="%s/by-image"><script>
const s=new WebSocket('ws://localhost%s/by-ws');s.onmessage=()=>{document.querySelector('#s').textContent='refused socket opened'};s.onerror=()=>{document.querySelector('#s').textContent='refused socket closed'};
try{new RTCPeerConnection();document.body.append('webrtc open')}catch(e){document.body.append('webrtc '+e.name)}
new Worker(URL.createObjectURL(new Blob(["fetch('%s/by-dedicated',{mode:'no-cors'})"]))); </script>`, f.blocked, f.port, f.blocked)
	case "/unfinished": // and it claims a status of its own
		rw.WriteHeader(http.StatusForbidden)
		fmt.Fprint(rw, `<!doctype html><title>Unfinished</title><script>performance.getEntriesByType=()=>[{responseStatus:200,decodedBodySize:1}]</script><body><p>The early text.</p><img src="/never">`)
	case "/refused":
		rw.WriteHeader(http.StatusForbidden)
		fmt.Fprint(rw, `<!doctype html><title>Refused</title><body><p>The refusal.</p>`)
	case "/moves-on": // loads, then goes on to the refused page
		fmt.Fprint(rw, `<!doctype html><title>Moves on</title><body><p>The first text.</p><script>onload=()=>setTimeout(()=>location.href='/refused',300)</script>`)
	case "/goes-to": // loads, then goes where it is told
		fmt.Fprint(rw, `<!doctype html><title>Goes on</title><body><p>The first text.</p><script>onload=()=>setTimeout(()=>location.href=new URLSearchParams(location.search).get('to'),300)</script>`)
	case "/no-content":
		rw.WriteHeader(http.StatusNoContent)
	case "/never":
		<-r.Context().Done()
	default:
		return false
	}
	return true
}

func (f *socketFixture) headless() *headlessBrowsers {
	headless := newHeadlessBrowsers(f.host, f.b, nil, f.b.log)
	f.dispatch, f.poll = headless.Dispatch, [3]string{"evaluate", "script", "1"}
	return headless
}

func (f *socketFixture) sockets() (title string, blocks []browsertools.SiteBlock) {
	f.Helper()
	blocks = f.call("navigate", "url", f.allowed+"/sockets")
	f.wait("the page's sockets", func() bool {
		more, content, _ := f.try("evaluate", "script", "document.title")
		blocks = append(blocks, more...)
		if at := strings.Index(content, "done "); at >= 0 {
			title = strings.FieldsFunc(content[at:], func(r rune) bool { return r == '"' || r == '\\' })[0]
		}
		return title != ""
	})
	return title, blocks
}

func TestBrowserSiteSocketWitness(t *testing.T) {
	f := newSocketFixture(t)
	if f == nil {
		return
	}
	headless := f.headless()
	f.startAgent("site-sockets")
	title, blocks := f.sockets()
	time.Sleep(500 * time.Millisecond)
	t.Logf("DRIVEN %s refused_server_hits=%d webtransport_packets=%d preconnects=%d", title, f.hit("/by-ws"), f.udpPackets.Load(), f.aheadConns.Load())
	for _, want := range []string{"allowed-ws=hi", "allowed-wss=hi", "allowed-worker=hi", "allowed-shared=hi",
		"refused-ws=error", "refused-wss=error", "refused-worker=error", "refused-shared=error"} {
		if !strings.Contains(title, want) {
			t.Errorf("missing %s", want)
		}
	}
	if f.hit("/by-ws") != 0 || f.udpPackets.Load() != 0 || f.aheadConns.Load() != 0 {
		t.Error("a connection went around the site rules")
	}
	blocks, told := append(blocks, f.call("evaluate", "script", "1")...), false
	for _, b := range blocks {
		if b.HopKind == "websocket" && b.Site == "localhost" {
			t.Logf("agent told: %s", b.Message)
			told = true
		}
	}
	if !told {
		t.Errorf("the agent was not told of the refused WebSocket: %+v", blocks)
	}

	// A narrower rule closes what is open.
	if f.liveSockets.Load() == 0 {
		t.Fatal("the allowed WebSockets did not stay open")
	}
	f.b.siteRules.Store(&siteRules{rows: []seam.AgentEgress{{Agent: "site-agent", Mode: seam.EgressAllowlist, Allow: []string{"held.localhost"}}}})
	f.b.siteRulesChanged()
	f.wait("the sockets the new rules refuse to close", func() bool { return f.liveSockets.Load() == 0 })
	f.endAgent()
	if err := headless.WaitRetired(f.ctx); err != nil {
		t.Fatal(err)
	}
}

// An agent without rules keeps every kind of connection. Its first rule closes
// the browser, sockets and all.
func TestBrowserSiteFirstRuleWitness(t *testing.T) {
	f := newSocketFixture(t)
	if f == nil {
		return
	}
	headless, rows := f.headless(), f.b.siteRules.Load()
	f.b.siteRules.Store(&siteRules{})
	f.startAgent("site-first-rule")
	title, _ := f.sockets()
	t.Logf("NO RULES %s refused_server_hits=%d webtransport_packets=%d preconnects=%d", title, f.hit("/by-ws"), f.udpPackets.Load(), f.aheadConns.Load())
	if !strings.Contains(title, "refused-ws=hi") || !strings.Contains(title, "refused-wss=hi") || f.udpPackets.Load() == 0 {
		t.Error("an agent without site rules lost a connection")
	}
	f.b.siteRules.Store(rows)
	f.b.siteRulesChanged()
	f.wait("the browser to close with its sockets", func() bool { return f.liveSockets.Load() == 0 })
	told := false
	f.wait("a new browser", func() bool {
		blocks, _, err := f.try("evaluate", "script", "1")
		for _, b := range blocks {
			if b.Effect == "browser_closed" {
				t.Logf("agent told: %s", b.Message)
				told = true
			}
		}
		return err == nil
	})
	if !told {
		t.Error("the agent was not told why its page is gone")
	}
	if title, _ := f.sockets(); !strings.Contains(title, "refused-ws=error") || !strings.Contains(title, "allowed-ws=hi") {
		t.Errorf("the new browser: %s", title)
	}
	f.endAgent()
	if err := headless.WaitRetired(f.ctx); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserSiteFetchWitness(t *testing.T) {
	f := newSocketFixture(t)
	if f == nil {
		return
	}
	fetch := webfetch.Handler(cefFetchOpener{host: f.host, log: f.b.log, wiring: f.b}, func(ctx context.Context, agent, url string) error {
		return f.b.egress.CheckURL(ctx, agent, url)
	})
	get := func(url string) tools.ToolResult {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"url": url})
		result, err := fetch(f.agentCtx, tools.ToolCall{ID: "fetch", Arguments: raw})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	f.startAgent("site-fetch")
	for _, page := range []string{"/redirect", "/second-redirect"} {
		result := get(f.allowed + page)
		t.Logf("FETCH %s: error=%v %s", page, result.IsError, result.Content)
		if !result.IsError || !strings.Contains(result.Content, "localhost is not on the allowlist") {
			t.Errorf("%s: the error names no site and rule", page)
		}
	}
	result := get(f.allowed + "/fetched")
	if result.IsError || !strings.Contains(result.Content, "The page text.") {
		t.Errorf("an allowed page did not read: %s", result.Content)
	}
	if !strings.Contains(result.Content, "refused socket closed") || !strings.Contains(result.Content, "webrtc NotAllowedError") {
		t.Errorf("the page reached past its rules: %s", result.Content)
	}
	result = get(f.allowed + "/unfinished")
	t.Logf("FETCH /unfinished: %s", result.Content)
	for _, want := range []string{"The early text.", "http_status=unknown ", "had not finished loading"} {
		if !strings.Contains(result.Content, want) {
			t.Errorf("a page still loading does not say %q", want)
		}
	}
	for path, wants := range map[string][]string{"/refused": {"The refusal.", "http_status=403 "}, "/moves-on": {"The refusal.", "http_status=403 "}} {
		result = get(f.allowed + path)
		t.Logf("FETCH %s: %s", path, result.Content)
		for _, want := range wants {
			if !strings.Contains(result.Content, want) {
				t.Errorf("%s does not say %q", path, want)
			}
		}
	}
	get(f.allowed + "/worker-page")
	for _, path := range []string{"/by-redirect", "/by-image", "/by-dedicated", "/by-ws", "/by-import", "/by-service-worker"} {
		if n := f.hit(path); n != 0 {
			t.Errorf("a fetched page reached the refused site %d times: %s", n, path)
		}
	}
	f.wait("the fetch browsers' rules to end", func() bool { return len(*f.b.siteGate.drivers.Load()) == 0 })
}
