//go:build cefsitewitness

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func agentFocusPages(_ *siteWitness, rw http.ResponseWriter, _ *http.Request) bool {
	fmt.Fprint(rw, `<!doctype html><title>Focus</title>
		<button id="plain" onclick="this.textContent='Clicked '+(++n)">Plain</button><input id="field">
		<script>let n=0</script>`)
	return true
}

// A page an agent drives must not hold X keyboard focus: the tab's input gate
// then no longer stands, and every later action on the tab is refused. A
// navigation and a mouse press both make Chromium take it.
func TestBrowserAgentPageFocusWitness(t *testing.T) {
	w := newSiteWitness(t, agentFocusPages)
	if w == nil {
		return
	}
	w.startAgent("focus-agent")
	step := func(args map[string]string) string {
		t.Helper()
		raw, _ := json.Marshal(args)
		result, err := w.dispatch(w.agentCtx, tools.ToolCall{ID: string(seam.NewOpaqueID()), Arguments: raw})
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if held, _, err := w.host.PageFocusOwner(w.b.activeHandle, false); err != nil || held != "shell_or_other" {
			t.Fatalf("after %v X focus is with %s (%v)", args, held, err)
		}
		return result.Content
	}
	const clicks = 10
	for _, page := range []string{"/one", "/two"} {
		step(map[string]string{"action": "navigate", "url": w.allowed + page})
		w.showing(w.allowed + page)
		for range clicks {
			step(map[string]string{"action": "click_selector", "selector": "#plain"})
		}
		if got := step(map[string]string{"action": "evaluate", "script": `document.querySelector("#plain").textContent`}); !strings.Contains(got, fmt.Sprintf("Clicked %d", clicks)) {
			t.Fatalf("the page saw other clicks than the agent's %d: %s", clicks, got)
		}
		// Digits: Linux sends letters to the page as other characters (text_key_linux.go).
		step(map[string]string{"action": "type_into_selector", "selector": "#field", "text": "123"})
		if got := step(map[string]string{"action": "evaluate", "script": `document.querySelector("#field").value`}); !strings.Contains(got, "123") {
			t.Fatalf("typed text did not arrive: %s", got)
		}
	}
	// The operator's own navigation, while the operation still owns the tab.
	step(map[string]string{"action": "navigate", "url": w.allowed + "/three"})
	w.operator(bridge.BrowserActionNavigate, w.allowed+"/four")
	w.showing(w.allowed + "/four")
}
