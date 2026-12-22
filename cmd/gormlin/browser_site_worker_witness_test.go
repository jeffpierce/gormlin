//go:build linux && cefsitewitness

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

func TestBrowserSiteWorkerRequestsRetainTabPolicyWitness(t *testing.T) {
	blockedRequests := make(chan string, 2)
	var allowed, blocked string
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/worker-page":
			fmt.Fprint(w, `<!doctype html><title>starting</title><script>
(async()=>{await navigator.serviceWorker.register('/worker.js');await navigator.serviceWorker.ready;
if(!navigator.serviceWorker.controller){location.reload();return;}
document.title=await fetch('/worker-target').then(r=>r.text());})();</script>`)
		case "/worker.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprintf(w, `self.addEventListener('install',e=>e.waitUntil(self.skipWaiting()));
self.addEventListener('activate',e=>e.waitUntil(self.clients.claim()));
self.addEventListener('fetch',e=>{if(new URL(e.request.url).pathname==='/worker-target')
e.respondWith(fetch(%q).then(()=>new Response('worker-network'),()=>new Response('worker-fallback')));});`, blocked+"/by-service-worker")
		case "/worker-target":
			fmt.Fprint(w, "network-fallback")
		case "/by-service-worker":
			blockedRequests <- r.URL.Path
			fmt.Fprint(w, "unexpected worker request")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	server.Start()
	defer server.Close()
	allowed = server.URL
	blocked = strings.Replace(allowed, "127.0.0.1", "localhost", 1)

	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	b, _, handle := startSiteBlockWitness(t, ctx)
	life, endOperation := context.WithCancel(ctx)
	defer endOperation()
	agentCtx := tools.WithExecutionContext(life, tools.ExecutionContext{
		OperationID: "site-worker-operation", StandingAgentID: "site-agent", ToolCallID: "worker-witness",
		AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "site-conversation"}},
		AcceptedAt:     time.Now(), OperationDone: life.Done(),
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull},
	})
	family := &browsertools.Family{AdmitMutation: b.admitBrowserMutation, Navigation: b.issueNavigation,
		ListTabs: b.listToolTabs, BeginAction: b.beginBrowserAgentAction, Host: b.adapter,
		DOM: cefDOM{hostAdapter: b.adapter, wiring: b}, SiteBlocks: b.takeSiteBlocks,
		TakeOperatorMark: b.takeOperatorMark}
	args, _ := json.Marshal(map[string]string{"action": "navigate", "url": allowed + "/worker-page"})
	if _, err := family.Dispatch(agentCtx, tools.ToolCall{ID: "worker-navigation", Arguments: args}); err != nil {
		t.Fatalf("agent navigation: %v", err)
	}
	dom := cefDOM{hostAdapter: b.adapter, wiring: b}
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		result, err := dom.Evaluate(agentCtx, "String(document.title)")
		if err == nil && result.Value == `"network-fallback"` {
			select {
			case request := <-blockedRequests:
				t.Fatalf("service worker reached an unscoped destination: %s", request)
			default:
				t.Logf("per-tab service worker bypass kept CEF request policy on handle %d", handle)
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("page was not served through the tab's network policy; blocked request=%v", len(blockedRequests))
}
