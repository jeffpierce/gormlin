//go:build cefsitewitness && (linux || windows)

package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Chromium's own resolver takes every *.test name to this machine, where the
// server is. The gate's resolver says so only from its second answer on.
const relayWitnessNames = "--host-resolver-rules=MAP *.test 127.0.0.1"

type relayWitness struct {
	*siteWitness
	ticks atomic.Int64 // of the open stream

	callMu sync.Mutex
	calls  map[string]int // names Gormlin resolved
}

func newRelayWitness(t *testing.T, switches ...string) *relayWitness {
	siteWitnessWith(t, append(switches, relayWitnessNames)...)
	r := &relayWitness{calls: map[string]int{}}
	w := newSiteWitness(t, func(w *siteWitness, rw http.ResponseWriter, req *http.Request) bool {
		switch req.URL.Path {
		case "/stream":
			for req.Context().Err() == nil {
				_, _ = fmt.Fprint(rw, "tick ")
				rw.(http.Flusher).Flush()
				r.ticks.Add(1)
				time.Sleep(50 * time.Millisecond)
			}
		case "/streaming":
			fmt.Fprint(rw, `<!doctype html><title>Streaming</title><script>fetch('/stream').then(async r=>{const s=r.body.getReader();for(let n=1;;n++){if((await s.read()).done){document.title='cut';return}}},()=>{document.title='cut'})</script>`)
		case "/flood":
			fmt.Fprintf(rw, `<!doctype html><title>Flood</title><script>let n=0;setInterval(()=>{new Image().src='%s/by-image?'+n++},10)</script>`, w.blocked)
		case "/webtransport":
			fmt.Fprintf(rw, `<!doctype html><title>waiting</title><script>new WebTransport("https://127.0.0.1:%s/x").ready.then(()=>{document.title="open"},()=>{document.title="refused"})</script>`, req.URL.RawQuery)
		case "/slow-redirect":
			time.Sleep(700 * time.Millisecond)
			http.Redirect(rw, req, w.blocked+"/by-redirect", http.StatusFound)
		default:
			return false
		}
		return true
	})
	if w == nil {
		return nil
	}
	r.siteWitness = w
	w.b.siteGate.resolve = func(_ context.Context, host string) ([]net.IPAddr, error) {
		r.callMu.Lock()
		defer r.callMu.Unlock()
		r.calls[host]++
		if (host == "rebind.test" || host == "kept.test") && r.calls[host] == 1 {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	return r
}

func (r *relayWitness) resolved(host string) int {
	r.callMu.Lock()
	defer r.callMu.Unlock()
	return r.calls[host]
}

func (r *relayWitness) open(url string, options tabCreateOptions) string {
	r.Helper()
	options.background, options.pageOwner = true, true
	id, err := r.b.createTabWith(r.ctx, url, false, options)
	if err != nil {
		r.Fatal(err)
	}
	return id
}

func (r *relayWitness) loads(url string, options tabCreateOptions) {
	r.Helper()
	id := r.open(url, options)
	r.wait("the person's page "+url, func() bool { return r.title(id) == "Fixture destination" })
}

// A name that is public when the agent's request is checked, and private when
// the connection is made.
func TestBrowserSiteRebindWitness(t *testing.T) {
	r := newRelayWitness(t)
	if r == nil {
		return
	}
	r.b.siteRules.Store(&siteRules{rows: []seam.AgentEgress{{Agent: "site-agent", Mode: seam.EgressDenyPrivate}}})
	// The person's tab leaves an open connection behind. The agent must not get it.
	r.loads("http://kept.test"+r.port+"/by-person", tabCreateOptions{})
	open := r.conns.Load()
	r.loads("http://kept.test"+r.port+"/by-person", tabCreateOptions{})
	t.Logf("the person's second page opened %d new connections", r.conns.Load()-open)
	r.startAgent("site-rebind")
	before := r.conns.Load()
	for _, name := range []string{"rebind", "kept"} {
		if err := r.navigateHeld("http://" + name + ".test" + r.port + "/by-" + name); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1500 * time.Millisecond)
		if n, c := r.hit("/by-"+name), r.conns.Load()-before; n != 0 || c != 0 {
			t.Errorf("%s: the private server got %d connections and %d requests from the agent's tab", name, c, n)
		}
		told := ""
		for range 20 {
			blocks, _, _ := r.try("list_tabs", "", "")
			for _, b := range blocks {
				told += fmt.Sprintf("%s %s: %s; ", b.HopKind, b.Effect, b.Message)
			}
		}
		t.Logf("agent told: %s", told)
		if !strings.Contains(told, "connection connection_refused: Blocked by your site rules: "+name+".test is loopback.") {
			t.Error("the agent was not told why")
		}
	}

	// The person's tabs meanwhile: a private server, a name the agent may not
	// visit, a WebSocket-like stream that outlives the driving.
	r.loads(r.allowed+"/plain", tabCreateOptions{})
	r.loads("http://persons.test"+r.port+"/by-person", tabCreateOptions{})
	r.loads(r.blocked+"/by-person", tabCreateOptions{})
	streaming := r.open("http://stream.test"+r.port+"/streaming", tabCreateOptions{})
	r.wait("the person's stream", func() bool { return r.ticks.Load() > 3 })
	if r.resolved("persons.test") == 0 || r.resolved("stream.test") == 0 {
		t.Error("the person's connections did not go through the relay")
	}
	// Other profiles are not part of it.
	r.loads("http://private.test"+r.port+"/by-person", tabCreateOptions{private: true})
	if r.resolved("private.test") != 0 {
		t.Error("a private tab's connections went through the ordinary profile's relay")
	}

	r.stopAgent()
	time.Sleep(time.Second)
	ticks := r.ticks.Load()
	r.loads("http://after.test"+r.port+"/by-person", tabCreateOptions{})
	if r.resolved("after.test") != 0 {
		t.Error("the earlier connection setting is not back after the driving")
	}
	r.wait("the stream to go on", func() bool { return r.ticks.Load() > ticks+5 })
	if got := r.title(streaming); got != "Streaming" {
		t.Errorf("the person's stream: %q", got)
	}
}

// An agent without rules needs no relay. Its first rule brings the tab it drives
// under one.
func TestBrowserSiteRelayFirstRuleWitness(t *testing.T) {
	r := newRelayWitness(t)
	if r == nil {
		return
	}
	rows := r.b.siteRules.Load()
	r.b.siteRules.Store(&siteRules{})
	r.startAgent("site-relay-first-rule")
	r.call("navigate", "url", r.allowed+"/plain")
	r.b.siteRules.Store(rows)
	r.b.siteRulesChanged()
	r.call("navigate", "url", r.allowed+"/links")
	r.loads("http://persons.test"+r.port+"/by-person", tabCreateOptions{})
	if r.resolved("persons.test") == 0 {
		t.Error("the profile did not come under the relay")
	}
	r.stopAgent()
}

// Resource refusals fill the list while a navigation is on its way.
func TestBrowserSiteFloodedNavigationWitness(t *testing.T) {
	r := newRelayWitness(t)
	if r == nil {
		return
	}
	r.startAgent("site-flood")
	r.call("navigate", "url", r.allowed+"/flood")
	started := time.Now()
	blocks, content, err := r.try("navigate", "url", r.allowed+"/slow-redirect")
	t.Logf("took %v, %d refusals, err=%v: %s", time.Since(started), len(blocks), err, content)
	if time.Since(started) > 3*time.Second {
		t.Error("the navigation waited for a page its rules had refused")
	}
	if last := blocks[len(blocks)-1]; last.HopKind != "redirect" {
		t.Errorf("the refused navigation is not among what the agent reads: %+v", blocks)
	}
	if !strings.Contains(content, "site_blocks_left_out") {
		t.Error("the agent was not told that refusals were left out")
	}
}

// What the person's tabs lose while an agent drives, and get back.
func TestBrowserSiteRelayCostWitness(t *testing.T) {
	r := newRelayWitness(t, "--origin-to-force-quic-on=*")
	if r == nil {
		return
	}
	udp, packets := stunCounter(t)
	secure := httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(rw, "<!doctype html><title>Over TCP</title>")
	}))
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", udp))
	if err != nil {
		t.Fatal(err)
	}
	secure.Listener.Close()
	secure.Listener = listener
	secure.StartTLS()
	t.Cleanup(secure.Close)
	quic := func(when string) int64 {
		for last := int64(-1); last != packets.Load(); time.Sleep(1500 * time.Millisecond) { // the last page may still be trying
			last = packets.Load()
		}
		before := packets.Load()
		id := r.open(fmt.Sprintf("https://127.0.0.1:%d/%s", udp, when), tabCreateOptions{})
		time.Sleep(1500 * time.Millisecond)
		t.Logf("%s: page title %q, %d UDP packets", when, r.title(id), packets.Load()-before)
		https := packets.Load()
		id = r.open(fmt.Sprintf("%s/webtransport?%d", r.allowed, udp), tabCreateOptions{})
		time.Sleep(1500 * time.Millisecond)
		t.Logf("%s: WebTransport %s, %d UDP packets", when, r.title(id), packets.Load()-https)
		if https == before != (packets.Load() == https) {
			t.Errorf("%s: HTTP/3 and WebTransport differ", when)
		}
		return packets.Load() - before
	}
	if quic("before") == 0 {
		t.Error("Chromium did not try HTTP/3 before the driving")
	}
	r.startAgent("site-cost")
	r.call("evaluate", "script", "1")
	if quic("driven") != 0 {
		t.Error("HTTP/3 went around the relay")
	}
	r.stopAgent()
	time.Sleep(time.Second)
	if quic("after") == 0 {
		t.Error("HTTP/3 did not come back")
	}
	r.operator(bridge.BrowserActionNavigate, r.allowed+"/plain")
}
