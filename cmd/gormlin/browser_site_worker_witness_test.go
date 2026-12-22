//go:build cefsitewitness && (linux || windows)

package main

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// siteWorkerPages registers a service worker whose script imports from, and
// whose fetch handler requests from, the refused site.
func siteWorkerPages(w *siteWitness, rw http.ResponseWriter, r *http.Request) bool {
	switch r.URL.Path {
	case "/worker-page":
		fmt.Fprint(rw, `<!doctype html><title>starting</title><script>
(async()=>{await navigator.serviceWorker.register('/worker.js');await navigator.serviceWorker.ready;
if(!navigator.serviceWorker.controller){location.reload();return;}
document.title=await fetch('/worker-target').then(r=>r.text());})().catch(e=>{document.title='failed '+e});</script>`)
	case "/worker.js":
		rw.Header().Set("Content-Type", "application/javascript")
		fmt.Fprintf(rw, `try{importScripts(%q)}catch(e){}
self.addEventListener('install',e=>e.waitUntil(self.skipWaiting()));
self.addEventListener('activate',e=>e.waitUntil(self.clients.claim()));
self.addEventListener('fetch',e=>{if(new URL(e.request.url).pathname==='/worker-target')
e.respondWith(fetch(%q,{mode:'no-cors'}).then(()=>new Response('worker-network'),()=>new Response('worker-fallback')));});`,
			w.blocked+"/by-import", w.blocked+"/by-service-worker")
	case "/by-import":
		rw.Header().Set("Content-Type", "application/javascript")
	case "/workers":
		fmt.Fprintf(rw, `<!doctype html><title>starting</title><script>
const body=u=>"fetch('"+u+"',{mode:'no-cors'}).then(()=>'network',()=>'fallback').then(v=>(self.reply||postMessage)(v))";
const blob=s=>URL.createObjectURL(new Blob([s],{type:'application/javascript'}));
const run=w=>new Promise(done=>{const p=w.port||w;p.onmessage=e=>done(e.data);w.onerror=()=>done('worker-error')});
(async()=>{const at=%q,out=[];
out.push(await run(new Worker(blob(body(at+'/by-dedicated')))));
out.push(await run(new Worker('data:application/javascript,'+encodeURIComponent(body(at+'/by-data-worker')))));
out.push(await run(new SharedWorker(blob("onconnect=e=>{self.reply=v=>e.ports[0].postMessage(v);"+body(at+'/by-shared')+"}"))));
out.push(await run(new SharedWorker('data:application/javascript,'+encodeURIComponent("onconnect=e=>{self.reply=v=>e.ports[0].postMessage(v);"+body(at+'/by-data-shared')+"}"))));
document.title='workers '+out.join(' ');})().catch(e=>{document.title='failed '+e});</script>`, w.blocked)
	case "/socket":
		fmt.Fprintf(rw, `<!doctype html><title>starting</title><script>
const s=new WebSocket(%q);s.onopen=s.onerror=e=>{document.title='socket '+e.type};</script>`, "ws://localhost"+w.port+"/by-websocket")
	default:
		return false
	}
	return true
}

func TestBrowserSiteWorkerWitness(t *testing.T) {
	w := newSiteWitness(t, siteWorkerPages)
	if w == nil {
		return
	}
	w.startAgent("site-worker-operation")
	blocks := w.call("navigate", "url", w.allowed+"/worker-page")
	// Registration: the script's own import is a worker request, and it can only
	// be the agent's if CEF names the worker's origin as its initiator.
	blocks = w.refused(blocks, w.blocked+"/by-import", "worker")
	w.refused(blocks, w.blocked+"/by-service-worker", "worker")
	w.wait("the worker's fallback answer", func() bool { return w.title("") == "worker-fallback" })

	// The operator's own site runs the same worker in another tab meanwhile.
	own := "http://own.localhost" + w.port
	tab, err := w.b.createTabWith(w.ctx, own+"/worker-page", false, tabCreateOptions{background: true, pageOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	w.wait("the operator's worker to reach the site", func() bool { return w.title(tab) == "worker-network" })

	w.stopAgent()
	before := w.hit("/by-service-worker")
	w.operator(bridge.BrowserActionNavigate, w.allowed+"/worker-page")
	w.wait("the released worker to reach the site", func() bool {
		return w.title("") == "worker-network" && w.hit("/by-service-worker") > before
	})
}

// A spawned agent's invisible browser has a profile of its own, so its workers
// are its own without looking at an origin.
func TestBrowserSiteHeadlessWitness(t *testing.T) {
	w := newSiteWitness(t, func(w *siteWitness, rw http.ResponseWriter, r *http.Request) bool {
		return siteBlockPages(w, rw, r) || siteWorkerPages(w, rw, r)
	})
	if w == nil {
		return
	}
	headless := newHeadlessBrowsers(w.host, w.b, nil, w.b.log)
	w.dispatch, w.poll = headless.Dispatch, [3]string{"evaluate", "script", "1"}
	w.startAgent("site-headless")
	w.refused(w.call("navigate", "url", w.allowed+"/redirect"), w.blocked+"/by-redirect", "redirect")
	images := w.refused(w.call("navigate", "url", w.allowed+"/images"), w.blocked+"/by-image", "resource")
	w.refused(images, w.blocked+"/by-asset-redirect", "resource")
	w.refused(w.call("navigate", "url", w.allowed+"/frame"), w.blocked+"/by-frame", "frame")
	blocks := w.refused(w.call("navigate", "url", w.allowed+"/worker-page"), w.blocked+"/by-import", "worker")
	w.refused(blocks, w.blocked+"/by-service-worker", "worker")
	w.endAgent()
	if err := headless.WaitRetired(w.ctx); err != nil {
		t.Fatal(err)
	}
	w.wait("the invisible browser's rules to end", func() bool { return len(*w.b.siteGate.drivers.Load()) == 0 })
}

// A private tab has its own profile: its workers answer to an agent driving a
// private tab, and leave the same site's workers in ordinary tabs alone.
func TestBrowserSitePrivateWitness(t *testing.T) {
	w := newSiteWitness(t, siteWorkerPages)
	if w == nil {
		return
	}
	w.b.privateAgentsDefault = func() (bool, seam.ConfigRevision) { return true, seam.ConfigRevisionInt(1) }
	ordinary := w.b.activeTabID
	if _, err := w.b.createTabWith(w.ctx, "about:blank", false, tabCreateOptions{private: true, pageOwner: true}); err != nil {
		t.Fatal(err)
	}
	w.startAgent("site-private")
	blocks := w.refused(w.call("navigate", "url", w.allowed+"/worker-page"), w.blocked+"/by-import", "worker")
	w.refused(blocks, w.blocked+"/by-service-worker", "worker")
	if err := w.host.NavigateContext(w.ctx, w.b.tabs[w.b.tabOrder[0]].Handle, w.allowed+"/worker-page"); err != nil {
		t.Fatal(err)
	}
	w.wait("the ordinary tab's worker to reach the site", func() bool { return w.title(ordinary) == "worker-network" })
	w.stopAgent()
}

func TestBrowserSiteOtherWorkersWitness(t *testing.T) {
	w := newSiteWitness(t, siteWorkerPages)
	if w == nil {
		return
	}
	w.startAgent("site-other-workers")
	w.call("navigate", "url", w.allowed+"/workers")
	w.wait("the workers", func() bool { title := w.title(""); return title != "starting" && title != "New tab" && title != "" })
	t.Logf("workers title=%q hits: dedicated=%d data=%d shared=%d data-shared=%d", w.title(""),
		w.hit("/by-dedicated"), w.hit("/by-data-worker"), w.hit("/by-shared"), w.hit("/by-data-shared"))
	if got := w.title(""); got != "workers fallback fallback fallback fallback" {
		t.Errorf("a worker reached the refused site: %s", got)
	}
	// WebSocket is outside this check. This records what happens; it asserts nothing.
	w.call("navigate", "url", w.allowed+"/socket")
	w.wait("the socket", func() bool { return len(w.title("")) > 6 && w.title("")[:6] == "socket" })
	t.Logf("WEBSOCKET to the refused site: title=%q server_hits=%d", w.title(""), w.hit("/by-websocket"))
}
