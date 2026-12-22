//go:build cefsitewitness && (linux || windows)

package main

import (
	"context"
	"encoding/json"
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
	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// siteWitness is one real browser, a local server, and an agent that may only
// reach 127.0.0.1. localhost is the same server under a name it may not reach;
// every /by-* request that arrives under a refused name is recorded.
type siteWitness struct {
	*testing.T
	ctx              context.Context
	b                *browserWiring
	host             *cef.Host
	dispatch         func(context.Context, tools.ToolCall) (tools.ToolResult, error)
	poll             [3]string // a call that changes nothing, to collect late refusals
	allowed, blocked string
	port             string
	agentCtx         context.Context
	endAgent         context.CancelFunc

	mu       sync.Mutex
	hits     map[string]int
	conns    atomic.Int64           // connections to the server
	reported atomic.Pointer[string] // what a page without a tab found (/rtc-report)
}

// siteWitnessSeed puts files in the witness's profile folder before it starts.
var siteWitnessSeed func(root string)

// newSiteWitness returns nil in a parent that ran the witness in a child.
func newSiteWitness(t *testing.T, pages func(w *siteWitness, rw http.ResponseWriter, r *http.Request) bool) *siteWitness {
	t.Helper()
	root, supervised := siteWitnessRoot(t)
	if supervised {
		return nil
	}
	if siteWitnessSeed != nil {
		siteWitnessSeed(root)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	t.Cleanup(cancel)
	w := &siteWitness{T: t, ctx: ctx, hits: map[string]int{}}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/by-") && !strings.HasPrefix(r.Host, "127.0.0.1:") {
			w.mu.Lock()
			w.hits[r.URL.Path]++
			w.mu.Unlock()
		}
		if r.URL.Path != "/by-memory" {
			rw.Header().Set("Cache-Control", "no-store")
		}
		if !pages(w, rw, r) {
			fmt.Fprint(rw, "<!doctype html><title>Fixture destination</title>")
		}
	}))
	w.allowed = "http://" + server.Listener.Addr().String()
	w.port = w.allowed[strings.LastIndex(w.allowed, ":"):]
	w.blocked = "http://localhost" + w.port
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			w.conns.Add(1)
		}
	}
	server.Start()
	t.Cleanup(server.Close)
	w.b, w.host = startSiteBlockWitness(t, ctx, root)
	family := &browsertools.Family{
		AdmitMutation: w.b.admitBrowserMutation, Navigation: w.b.issueNavigation, ListTabs: w.b.listToolTabs,
		BeginAction: w.b.beginBrowserAgentAction, Host: w.b.adapter, DOM: cefDOM{hostAdapter: w.b.adapter, wiring: w.b},
		SiteBlocks: w.b.takeSiteBlocks, TakeOperatorMark: w.b.takeOperatorMark, NewTab: w.b.newToolTab,
	}
	w.dispatch, w.poll = family.Dispatch, [3]string{"list_tabs", "", ""}
	return w
}

func (w *siteWitness) hit(path string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hits[path]
}

func (w *siteWitness) startAgent(operation seam.OpaqueID) {
	life, cancel := context.WithCancel(w.ctx)
	w.endAgent = cancel
	w.Cleanup(cancel)
	w.agentCtx = tools.WithExecutionContext(tools.WithOrigin(life, tools.Origin{Kind: "site-witness", ID: "site-agent"}), tools.ExecutionContext{
		OperationID: operation, StandingAgentID: "site-agent",
		AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "site-conversation"}},
		AcceptedAt:     time.Now(), OperationDone: life.Done(),
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull},
	})
}

// stopAgent ends the operation and waits until nothing is under site rules.
func (w *siteWitness) stopAgent() {
	w.Helper()
	w.endAgent()
	w.wait("the operation to release the browser", func() bool {
		return w.b.ownerSnapshot().State == seam.BrowserOwnerHuman && len(*w.b.siteGate.drivers.Load()) == 0
	})
}

func (w *siteWitness) wait(what string, ready func() bool) {
	w.Helper()
	for deadline := time.Now().Add(8 * time.Second); !ready(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			w.Fatalf("still waiting for %s", what)
		}
	}
}

func (w *siteWitness) try(action, key, value string) ([]browsertools.SiteBlock, string, error) {
	args := map[string]string{"action": action}
	if key != "" {
		args[key] = value
	}
	raw, _ := json.Marshal(args)
	result, err := w.dispatch(w.agentCtx, tools.ToolCall{ID: string(seam.NewOpaqueID()), Arguments: raw})
	var blocks []browsertools.SiteBlock
	for _, block := range result.Blocks {
		var note struct {
			Blocks []browsertools.SiteBlock `json:"site_blocks"`
		}
		if len(block.Data) > 0 && json.Unmarshal(block.Data, &note) == nil {
			blocks = append(blocks, note.Blocks...)
		}
	}
	if err != nil { // a failed call carries its refusals in the error the agent reads
		var note struct {
			Blocks []browsertools.SiteBlock `json:"site_blocks"`
		}
		if at := strings.Index(err.Error(), `{"site_blocks"`); at >= 0 && json.NewDecoder(strings.NewReader(err.Error()[at:])).Decode(&note) == nil {
			blocks = append(blocks, note.Blocks...)
		}
	}
	return blocks, result.Content, err
}

func (w *siteWitness) call(action, key, value string) []browsertools.SiteBlock {
	w.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		blocks, _, err := w.try(action, key, value)
		if err == nil {
			return blocks
		}
		// The last operation's input lease may still be settling.
		if !strings.Contains(err.Error(), "transition_busy") || time.Now().After(deadline) {
			w.Fatalf("%s: %v", action, err)
		}
	}
}

// refused waits for the agent to be told target was blocked on one of hops, and
// checks the server never saw the agent's request.
func (w *siteWitness) refused(blocks []browsertools.SiteBlock, target string, hops ...string) []browsertools.SiteBlock {
	w.Helper()
	path := target[strings.Index(target, w.port)+len(w.port):]
	before := w.hit(path)
	w.wait("a refusal of "+target, func() bool {
		for _, block := range blocks {
			if block.URL == target && strings.Contains(strings.Join(hops, " "), block.HopKind) && strings.Contains(block.Message, block.Site) {
				w.Logf("agent told: hop=%s %s", block.HopKind, block.Message)
				return true
			}
		}
		more, _, _ := w.try(w.poll[0], w.poll[1], w.poll[2])
		blocks = append(blocks, more...)
		return false
	})
	if now := w.hit(path); now != before {
		w.Fatalf("the refused request reached %s", target)
	}
	return blocks
}

func (w *siteWitness) operator(action seam.BrowserControlAction, target string) {
	w.Helper()
	result, err := w.b.BrowserControl(w.ctx, bridge.BrowserControlEvent{Action: action, URL: target})
	if err != nil || result.Navigation == nil || result.Navigation.Outcome != "issued" {
		w.Fatalf("operator %s: outcome=%+v error=%v", action, result.Navigation, err)
	}
}

func (w *siteWitness) showing(target string) {
	w.Helper()
	w.wait("the tab to show "+target, func() bool {
		w.b.mu.Lock()
		defer w.b.mu.Unlock()
		return w.b.url == target && !w.b.loading
	})
}

func (w *siteWitness) reached(path string) {
	w.Helper()
	w.wait("the operator's request to "+path, func() bool { return w.hit(path) > 0 })
}

// title reads a tab's title without driving it.
func (w *siteWitness) title(tabID string) string {
	w.b.mu.Lock()
	defer w.b.mu.Unlock()
	if tabID == "" {
		tabID = w.b.activeTabID
	}
	if tab := w.b.tabByIDLocked(tabID); tab != nil {
		return tab.Title
	}
	return ""
}
