//go:build cefsitewitness && (linux || windows)

package main

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBrowserSiteWebRTCWitness(t *testing.T) {
	var stun int
	var packets *atomic.Int64
	w := newSiteWitness(t, func(w *siteWitness, rw http.ResponseWriter, r *http.Request) bool {
		return webRTCPages(stun)(w, rw, r)
	})
	if w == nil {
		return
	}
	stun, packets = stunCounter(t)
	w.startAgent("site-webrtc")
	blocks := w.call("navigate", "url", w.allowed+"/rtc")
	title := w.webRTCTitle("")
	time.Sleep(700 * time.Millisecond)
	t.Logf("DRIVEN %s packets=%d", title, packets.Load())
	if strings.Contains(title, webRTCOpened) || packets.Load() != 0 {
		t.Errorf("a driven page opened WebRTC: %s, %d packets", title, packets.Load())
	}
	w.wait("the agent to be told", func() bool {
		for _, b := range blocks {
			if b.HopKind == siteHopWebRTC {
				t.Logf("agent told: %s", b.Message)
				return true
			}
		}
		more, _, _ := w.try("list_tabs", "", "")
		blocks = append(blocks, more...)
		return false
	})

	// The operator's tab on the same site shares the renderer process.
	other, err := w.b.createTabWith(w.ctx, w.allowed+"/rtc", false, tabCreateOptions{background: true, pageOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	if title := w.webRTCTitle(other); strings.Contains(title, "Error") {
		t.Errorf("the operator's tab lost WebRTC: %s", title)
	}
	w.wait("the operator's WebRTC packets", func() bool { return packets.Load() > 0 })

	w.stopAgent()
	w.operator(bridge.BrowserActionNavigate, w.allowed+"/rtc?after")
	w.showing(w.allowed + "/rtc?after")
	if title := w.webRTCTitle(""); strings.Contains(title, "Error") {
		t.Errorf("a page loaded after driving ended has no WebRTC: %s", title)
	}
}

// nextOperation goes on in a new operation, which finds the page the last one
// left. Under Xvfb an operation's second input action is refused for the
// agent's cursor window, at every commit.
func (w *siteWitness) nextOperation(id seam.OpaqueID) {
	w.Helper()
	w.stopAgent()
	w.startAgent(id)
}

func TestBrowserSiteWebRTCPopupWitness(t *testing.T) {
	var stun int
	var packets *atomic.Int64
	w := newSiteWitness(t, func(w *siteWitness, rw http.ResponseWriter, r *http.Request) bool {
		return webRTCPages(stun)(w, rw, r)
	})
	if w == nil {
		return
	}
	stun, packets = stunCounter(t)
	w.startAgent("site-webrtc-popup")
	w.call("navigate", "url", w.allowed+"/rtc-popup")
	w.nextOperation("site-webrtc-popup-click")
	w.call("click_selector", "selector", "#popup")
	// On Linux the popup is a window of its own, not a tab.
	w.wait("the popup's WebRTC attempts", func() bool { return w.reported.Load() != nil })
	title := *w.reported.Load()
	time.Sleep(700 * time.Millisecond)
	if strings.Contains(title, webRTCOpened) || packets.Load() != 0 {
		t.Errorf("a driven page's popup opened WebRTC: %s, %d packets", title, packets.Load())
	}
}

// A window a page opens is scriptable the moment it exists, before it loads
// anything, and its constructors are its own.
func TestBrowserSiteWebRTCWindowWitness(t *testing.T) {
	var stun int
	var packets *atomic.Int64
	w := newSiteWitness(t, func(w *siteWitness, rw http.ResponseWriter, r *http.Request) bool {
		return webRTCPages(stun)(w, rw, r)
	})
	if w == nil {
		return
	}
	stun, packets = stunCounter(t)
	w.startAgent("site-webrtc-window")
	w.call("evaluate", "script", "1")
	for i, make := range []string{
		`()=>from("tab",newWindow("about:blank"))`,
		`()=>from("window",newWindow("about:blank","w","width=200,height=120,left=20000,top=20000"))`,
		`async()=>from("pip",await documentPictureInPicture.requestWindow({width:200,height:120}).catch(e=>{document.title+=" "+e.name}))`,
	} {
		w.b.mu.Lock()
		first := w.b.tabs[w.b.tabOrder[0]].ID
		w.b.mu.Unlock()
		_ = w.b.switchToolTab(w.agentCtx, first)
		w.nextOperation(seam.OpaqueID("site-webrtc-window-" + strconv.Itoa(i)))
		w.call("navigate", "url", w.allowed+"/rtc-windows?make="+url.QueryEscape(make))
		w.wait("the opener", func() bool { return w.title(first) == "Windows" })
		w.nextOperation(seam.OpaqueID("site-webrtc-window-click-" + strconv.Itoa(i)))
		w.call("click_selector", "selector", "#go")
		hideSiteWitnessWindows()
		w.wait("the new window", func() bool { hideSiteWitnessWindows(); return w.title(first) != "Windows" })
		time.Sleep(500 * time.Millisecond)
		t.Logf("%s: title=%q packets=%d", make, w.title(first), packets.Load())
		if strings.Contains(w.title(first), webRTCOpened) || packets.Load() != 0 {
			t.Errorf("a window's constructor opened WebRTC")
		}
	}
}

// A page open before the agent came keeps its constructor and its connections.
func TestBrowserSiteWebRTCOpenPageWitness(t *testing.T) {
	var stun int
	var packets *atomic.Int64
	w := newSiteWitness(t, func(w *siteWitness, rw http.ResponseWriter, r *http.Request) bool {
		return webRTCPages(stun)(w, rw, r)
	})
	if w == nil {
		return
	}
	stun, packets = stunCounter(t)
	silent := func(when string) {
		t.Helper()
		before := packets.Load()
		time.Sleep(1500 * time.Millisecond)
		if after := packets.Load(); after != before {
			t.Errorf("%s: %d WebRTC packets left", when, after-before)
		}
	}
	w.operator(bridge.BrowserActionNavigate, w.allowed+"/rtc-kept")
	w.showing(w.allowed + "/rtc-kept")
	w.wait("the operator's WebRTC packets", func() bool { return packets.Load() > 0 })
	w.startAgent("site-webrtc-open")
	if _, _, err := w.try("evaluate", "script", "1"); err == nil || !strings.Contains(err.Error(), "WebRTC") {
		t.Errorf("the agent acted on a page made before its rules: %v", err)
	}
	if len(*w.b.siteGate.drivers.Load()) != 0 {
		t.Error("the refused action left the tab driven")
	}
	before := packets.Load()
	w.wait("the operator's page to be untouched", func() bool { return packets.Load() > before })

	// Loading it again under the rules ends its connections.
	w.call("reload", "", "")
	w.showing(w.allowed + "/rtc-kept")
	time.Sleep(time.Second)
	silent("after the reload")
	w.call("evaluate", "script", "1")
	w.stopAgent()

	// Chromium keeps such a page in memory and brings it back running. The
	// operator's next one, still in there, may not come back to the agent.
	w.operator(bridge.BrowserActionNavigate, w.allowed+"/rtc-kept?first")
	w.showing(w.allowed + "/rtc-kept?first")
	w.operator(bridge.BrowserActionNavigate, w.blocked+"/plain")
	w.showing(w.blocked + "/plain")
	w.operator(bridge.BrowserActionBack, "")
	w.wait("Chromium to restore a page from memory", func() bool { return w.title("") == "restored" })
	w.operator(bridge.BrowserActionNavigate, w.allowed+"/rtc-kept?second")
	w.showing(w.allowed + "/rtc-kept?second")
	w.operator(bridge.BrowserActionNavigate, w.blocked+"/plain?second")
	w.showing(w.blocked + "/plain?second")
	w.startAgent("site-webrtc-memory")
	w.call("navigate", "url", w.allowed+"/back")
	w.wait("the page's own history.go", func() bool { return w.title("") == "kept" || w.title("") == "restored" })
	t.Logf("BACK title=%q", w.title(""))
	if w.title("") == "restored" {
		t.Error("a page made before the rules came back from memory")
	}
	time.Sleep(500 * time.Millisecond)
	silent("after going back")

	// The next operation finds the page the last one left, and may go on.
	w.stopAgent()
	w.startAgent("site-webrtc-next")
	w.call("evaluate", "script", "document.body.append(document.createElement('iframe'))")
	silent("in the next operation")
}

func TestBrowserSiteWebRTCHeadlessWitness(t *testing.T) {
	var stun int
	var packets *atomic.Int64
	w := newSiteWitness(t, func(w *siteWitness, rw http.ResponseWriter, r *http.Request) bool {
		return webRTCPages(stun)(w, rw, r)
	})
	if w == nil {
		return
	}
	stun, packets = stunCounter(t)
	headless := newHeadlessBrowsers(w.host, w.b, nil, w.b.log)
	w.dispatch, w.poll = headless.Dispatch, [3]string{"evaluate", "script", "1"}
	run := func(operation seam.OpaqueID) string {
		w.startAgent(operation)
		w.call("navigate", "url", w.allowed+"/rtc")
		title := ""
		w.wait("the WebRTC attempts", func() bool {
			_, title, _ = w.try("evaluate", "script", "document.title")
			return strings.Contains(title, "child=")
		})
		w.endAgent()
		if err := headless.WaitRetired(w.ctx); err != nil {
			t.Fatal(err)
		}
		return title
	}
	if title := run("site-webrtc-headless"); strings.Contains(title, webRTCOpened) || packets.Load() != 0 {
		t.Errorf("an invisible browser opened WebRTC: %s, %d packets", title, packets.Load())
	}
	// An agent without a row keeps it.
	w.b.siteRules.Store(&siteRules{})
	if title := run("site-webrtc-no-row"); strings.Contains(title, "Error") {
		t.Errorf("an agent with no site rules lost WebRTC: %s", title)
	}
}
