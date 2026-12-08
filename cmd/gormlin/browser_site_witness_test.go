//go:build linux && cefsitewitness

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// Run the cefsitewitness test binary under Xvfb with GORMLIN_CEF_RELEASE_DIR
// pointing at the pinned Linux CEF package. Its CEF children re-exec this binary.
func TestMain(m *testing.M) {
	runtime.LockOSThread()
	code, err := cef.Bootstrap(os.Getenv("GORMLIN_CEF_RELEASE_DIR"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if code >= 0 {
		os.Exit(code)
	}
	if err := cef.RunMainThread(func() error { code = m.Run(); return nil }); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(code)
}

func TestBrowserSiteBlockWitness(t *testing.T) {
	witness := make(chan string, 128)
	var allowed, blocked string
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if strings.HasPrefix(r.Host, "localhost:") && strings.HasPrefix(r.URL.Path, "/by-") {
			witness <- r.URL.Path
		}
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, blocked+"/by-redirect", http.StatusFound)
		case "/asset-redirect":
			http.Redirect(w, r, blocked+"/by-asset-redirect", http.StatusFound)
		case "/links":
			fmt.Fprintf(w, `<!doctype html><title>Links</title>
				<a id="link" href="%s/by-link">Follow link</a>
				<form action="%s/by-form"><input name="q" id="query"><button>Go</button></form>
				<a id="popup" target="_blank" href="%s/by-popup">Open popup</a>`, blocked, blocked, blocked)
		case "/images":
			fmt.Fprintf(w, `<!doctype html><title>Images</title><img src="%s/by-image"><img src="/asset-redirect">`, blocked)
		default:
			fmt.Fprint(w, "<!doctype html><title>Fixture destination</title>")
		}
	}))
	allowed = "http://" + server.Listener.Addr().String()
	blocked = strings.Replace(allowed, "127.0.0.1", "localhost", 1)
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	b, host, handle := startSiteBlockWitness(t, ctx)
	var agentCtx context.Context
	var releaseAgent context.CancelFunc
	startAgent := func(operation seam.OpaqueID) {
		life, cancel := context.WithCancel(ctx)
		releaseAgent = cancel
		t.Cleanup(cancel)
		agentCtx = tools.WithExecutionContext(life, tools.ExecutionContext{
			OperationID: operation, StandingAgentID: "site-agent",
			AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "site-conversation"}},
			AcceptedAt:     time.Now(), OperationDone: life.Done(),
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull},
		})
	}
	giveBrowserToOperator := func() {
		t.Helper()
		releaseAgent()
		for b.ownerSnapshot().State != seam.BrowserOwnerHuman {
			if ctx.Err() != nil {
				t.Fatal("agent did not release the native browser lease")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	startAgent("site-operation")
	family := &browsertools.Family{
		AdmitMutation: b.admitBrowserMutation, Navigation: b.issueNavigation, ListTabs: b.listToolTabs,
		BeginAction: b.beginBrowserAgentAction, Host: b.adapter, DOM: cefDOM{hostAdapter: b.adapter, wiring: b},
		SiteBlocks: b.takeSiteBlocks, TakeOperatorMark: b.takeOperatorMark,
	}
	call := func(action, key, value string) []browsertools.SiteBlock {
		t.Helper()
		args := map[string]string{"action": action}
		if key != "" {
			args[key] = value
		}
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		result, err := family.Dispatch(agentCtx, tools.ToolCall{ID: string(seam.NewOpaqueID()), Arguments: raw})
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		var blocks []browsertools.SiteBlock
		for _, block := range result.Blocks {
			var note struct {
				Blocks []browsertools.SiteBlock `json:"site_blocks"`
			}
			if len(block.Data) > 0 && json.Unmarshal(block.Data, &note) == nil {
				blocks = append(blocks, note.Blocks...)
			}
		}
		return blocks
	}
	observeBlock := func(result []browsertools.SiteBlock, path string) []browsertools.SiteBlock {
		t.Helper()
		target := blocked + path
		found := func() bool {
			for _, block := range result {
				if block.URL == target && block.Rule == "is not on the allowlist" && block.Effect == "request_cancelled" {
					t.Logf("agent tool refusal observed: %+v", block)
					return true
				}
			}
			return false
		}
		for limit := time.Now().Add(3 * time.Second); !found(); {
			if time.Now().After(limit) {
				t.Fatalf("missing tool refusal for %s: %+v", target, result)
			}
			time.Sleep(35 * time.Millisecond)
			result = append(result, call("list_tabs", "", "")...)
		}
		select {
		case hit := <-witness:
			t.Fatalf("agent emitted blocked HTTP request %s", hit)
		default:
		}
		return result
	}
	operatorControl := func(action seam.BrowserControlAction, target string) {
		t.Helper()
		result, err := b.BrowserControl(ctx, bridge.BrowserControlEvent{Action: action, URL: target})
		if err != nil || result.Navigation == nil || result.Navigation.Outcome != "issued" {
			t.Fatalf("operator %s: outcome=%+v error=%v", action, result.Navigation, err)
		}
	}
	operatorNavigate := func(path string) {
		t.Helper()
		operatorControl(bridge.BrowserActionNavigate, allowed+path)
	}
	waitURL := func(target string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			b.mu.Lock()
			current, loading := b.url, b.loading
			b.mu.Unlock()
			if current == target && !loading {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("tab did not finish at %s (current %s, loading %t)", target, current, loading)
			}
		}
	}
	operatorHits := make(map[string]bool)
	waitHit := func(path string) {
		t.Helper()
		for !operatorHits[path] {
			select {
			case hit := <-witness:
				operatorHits[hit] = true
				t.Logf("operator HTTP request observed: %s", hit)
			case <-ctx.Done():
				t.Fatalf("did not observe operator HTTP request %s", path)
			}
		}
	}
	observeBlock(call("navigate", "url", allowed+"/redirect"), "/by-redirect")
	images := observeBlock(call("navigate", "url", allowed+"/images"), "/by-image")
	observeBlock(images, "/by-asset-redirect")
	call("navigate", "url", allowed+"/links")
	observeBlock(call("evaluate", "script", `document.querySelector("form").requestSubmit()`), "/by-form")
	observeBlock(call("evaluate", "script", `document.querySelector("#link").click()`), "/by-link")
	giveBrowserToOperator()
	operatorNavigate("/redirect")
	waitHit("/by-redirect")
	operatorNavigate("/images")
	waitHit("/by-image")
	waitHit("/by-asset-redirect")
	operatorNavigate("/links")
	deadline := time.Now().Add(5 * time.Second)
	for {
		result, err := host.ReadContextEval(ctx, handle, nil, `document.querySelector("#link")?.id`)
		if err == nil && strings.Contains(result.Value, "link") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("operator page never showed link: %v", err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := host.ReadContextEval(ctx, handle, nil, `(() => { document.querySelector("#link").click(); return "clicked" })()`); err != nil {
		t.Fatal(err)
	}
	waitHit("/by-link")
	waitURL(blocked + "/by-link")
	drainHits := func() {
		for len(witness) > 0 {
			<-witness
		}
	}
	drainHits()
	startAgent("site-reload")
	observeBlock(call("reload", "", ""), "/by-link")
	giveBrowserToOperator()

	operatorNavigate("/links")
	waitURL(allowed + "/links")
	startAgent("site-back")
	observeBlock(call("back", "", ""), "/by-link")
	giveBrowserToOperator()

	operatorControl(bridge.BrowserActionNavigate, blocked+"/by-forward")
	waitHit("/by-forward")
	waitURL(blocked + "/by-forward")
	operatorControl(bridge.BrowserActionBack, "")
	waitURL(allowed + "/links")
	drainHits()
	startAgent("site-forward")
	observeBlock(call("forward", "", ""), "/by-forward")
	giveBrowserToOperator()
}
