//go:build cefsitewitness && (linux || windows)

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
)

func siteBlockPages(w *siteWitness, rw http.ResponseWriter, r *http.Request) bool {
	page := func(title, body string, args ...any) {
		fmt.Fprintf(rw, "<!doctype html><title>"+title+"</title>"+body, args...)
	}
	switch r.URL.Path {
	case "/redirect":
		http.Redirect(rw, r, w.blocked+"/by-redirect", http.StatusFound)
	case "/second-redirect":
		http.Redirect(rw, r, w.allowed+"/redirect", http.StatusFound)
	case "/asset-redirect":
		http.Redirect(rw, r, w.blocked+"/by-asset-redirect", http.StatusFound)
	case "/links":
		page("Links", `<a id="link" href="%[1]s/by-link">Follow link</a>
			<form action="%[1]s/by-form"><input name="q" id="query"><button>Go</button></form>
			<a id="popup" style="display:block" target="_blank" href="%[1]s/by-popup">Open popup</a>
			<a id="popup-ok" style="display:block" target="_blank" href="/images?popup">Open allowed popup</a>`, w.blocked)
	case "/images":
		page("Images", `<img src="%s/by-image"><img src="/asset-redirect">`, w.blocked)
	case "/frame":
		page("Frame", `<iframe src="%s/by-frame"></iframe>`, w.blocked)
	default:
		return false
	}
	return true
}

func TestBrowserSiteBlockWitness(t *testing.T) {
	w := newSiteWitness(t, siteBlockPages)
	if w == nil {
		return
	}
	w.startAgent("site-operation")
	w.refused(w.call("navigate", "url", w.allowed+"/redirect"), w.blocked+"/by-redirect", "redirect")
	w.refused(w.call("navigate", "url", w.allowed+"/second-redirect"), w.blocked+"/by-redirect", "redirect")
	images := w.refused(w.call("navigate", "url", w.allowed+"/images"), w.blocked+"/by-image", "resource")
	// The first load of an image is allowed; only its redirect is not. CEF must
	// ask again for the redirect or this never appears.
	w.refused(images, w.blocked+"/by-asset-redirect", "resource")
	w.refused(w.call("navigate", "url", w.allowed+"/frame"), w.blocked+"/by-frame", "frame")
	w.call("navigate", "url", w.allowed+"/links")
	w.refused(w.call("evaluate", "script", `document.querySelector("form").requestSubmit()`), w.blocked+"/by-form", "navigation")
	w.refused(w.call("evaluate", "script", `document.querySelector("#link").click()`), w.blocked+"/by-link", "navigation")

	// The operator browses the refused site in another tab meanwhile.
	other, err := w.b.createTabWith(w.ctx, w.blocked+"/by-operator", false, tabCreateOptions{background: true, pageOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	w.reached("/by-operator")
	w.wait("the operator's page", func() bool { return w.title(other) == "Fixture destination" })

	w.stopAgent()
	for _, step := range []struct{ page, path string }{{"/redirect", "/by-redirect"}, {"/images", "/by-image"}, {"/images", "/by-asset-redirect"}, {"/frame", "/by-frame"}} {
		w.operator(bridge.BrowserActionNavigate, w.allowed+step.page)
		w.reached(step.path)
	}
}

func TestBrowserSiteBlockHistoryWitness(t *testing.T) {
	w := newSiteWitness(t, siteBlockPages)
	if w == nil {
		return
	}
	w.operator(bridge.BrowserActionNavigate, w.blocked+"/by-link")
	w.showing(w.blocked + "/by-link")
	w.startAgent("site-reload")
	w.refused(w.call("reload", "", ""), w.blocked+"/by-link", "navigation")
	w.stopAgent()

	w.operator(bridge.BrowserActionNavigate, w.allowed+"/links")
	w.showing(w.allowed + "/links")
	w.startAgent("site-back")
	w.refused(w.call("back", "", ""), w.blocked+"/by-link", "navigation")
	w.stopAgent()

	w.operator(bridge.BrowserActionNavigate, w.blocked+"/by-forward")
	w.showing(w.blocked + "/by-forward")
	w.operator(bridge.BrowserActionBack, "")
	w.showing(w.allowed + "/links")
	w.startAgent("site-forward")
	w.refused(w.call("forward", "", ""), w.blocked+"/by-forward", "navigation")
	w.stopAgent()

	// A page Chromium kept in memory, under a listed name that turns out to be a
	// metadata address: no verdict exists when the agent goes back to it. The
	// page was made before the rules, so it is thrown out and asked for again.
	memory := "http://metadata.localhost" + w.port + "/by-memory"
	w.operator(bridge.BrowserActionNavigate, memory)
	w.showing(memory)
	w.operator(bridge.BrowserActionNavigate, w.allowed+"/links")
	w.showing(w.allowed + "/links")
	w.startAgent("site-memory")
	w.refused(w.call("back", "", ""), memory, "navigation")
	if _, content, err := w.try("read_page", "", ""); err == nil && strings.Contains(content, "Fixture destination") {
		t.Fatalf("the agent read the refused page: %s", content)
	}
	w.showing(w.allowed + "/links")

	// The person takes the tab back while the operation still runs.
	free := func() bool { return len(*w.b.siteGate.drivers.Load()) == 0 }
	w.operator(bridge.BrowserActionNavigate, w.blocked+"/by-operator")
	w.reached("/by-operator")
	w.wait("the operator's navigation to end the rules", free)
	w.stopAgent()
	w.startAgent("site-wheel")
	w.call("navigate", "url", w.allowed+"/links")
	if free() {
		t.Fatal("the agent drove the tab without its site rules")
	}
	if result, err := w.b.BrowserControl(w.ctx, bridge.BrowserControlEvent{Action: "take_wheel"}); err != nil || result.Outcome != "accepted" {
		t.Fatalf("take the wheel: %+v %v", result, err)
	}
	w.wait("Take the wheel to end the rules", free)
}

// A listed name still needs its addresses checked. CEF holds the request while
// the gate resolves it, then sends or cancels it.
func TestBrowserSiteBlockHeldRequestWitness(t *testing.T) {
	w := newSiteWitness(t, siteBlockPages)
	if w == nil {
		return
	}
	held := "http://held.localhost" + w.port
	w.startAgent("site-held")
	started := time.Now()
	if err := w.navigateHeld(held + "/links"); err != nil {
		t.Fatal(err)
	}
	w.showing(held + "/links")
	if took := time.Since(started); took < siteWitnessDelay {
		t.Fatalf("the page loaded in %v, before its host was checked", took)
	}
	target := "http://metadata.localhost" + w.port + "/by-metadata"
	w.refused(w.call("evaluate", "script", fmt.Sprintf(`location.href=%q`, target)), target, "navigation")
}

// navigateHeld goes around the tool's own preflight, whose resolver does not
// know the witness's names, straight to the engine.
func (w *siteWitness) navigateHeld(url string) error {
	w.call("evaluate", "script", `"driving"`)
	return w.b.adapter.Navigate(w.agentCtx, url)
}

func TestBrowserSiteBlockPopupWitness(t *testing.T) {
	w := newSiteWitness(t, siteBlockPages)
	if w == nil {
		return
	}
	w.startAgent("site-popup")
	w.call("navigate", "url", w.allowed+"/links")
	w.refused(w.call("click_selector", "selector", "#popup"), w.blocked+"/by-popup", "popup")
	// An allowed popup stays under the same rules from its first request.
	w.refused(w.call("click_selector", "selector", "#popup-ok"), w.blocked+"/by-image", "resource")
}
