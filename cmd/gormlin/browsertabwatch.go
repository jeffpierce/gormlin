package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tabwatch"
)

// tabWatchTailUnits is the tail of the element's text the probe hashes (UTF-16
// units); the full length is returned too, so a change that leaves the tail
// the same still moves the digest when the length moves.
const tabWatchTailUnits = 32768

// tabWatchExpression is one read-only measurement of the element matching the
// want's selector. It compares the document's own URL with the want's URL in
// the renderer, before touching the element: a navigation between the tab
// lookup and the read cannot feed another page's text into the watch, and the
// comparison is over the full URL, never a clipped one. It returns a digest of
// the element's text - the full length and two 32-bit hashes of its last
// tabWatchTailUnits units - never the text itself: the CEF reply cap is 131072
// units and an escape-heavy text would otherwise outgrow it.
func tabWatchExpression(want seam.BrowserTabWant) string {
	urlLit, _ := json.Marshal(want.URL)
	selLit, _ := json.Marshal(want.Selector)
	tail := strconv.Itoa(tabWatchTailUnits)
	return `(function(){try{if(String(location.href)!==` + string(urlLit) + `)return JSON.stringify({found:false});` +
		`var el=document.querySelector(` + string(selLit) + `);` +
		`if(!el)return JSON.stringify({found:false});` +
		`var t=String(el.innerText||el.textContent||""),n=t.length,s=n>` + tail + `?t.slice(-` + tail + `):t;` +
		`var a=2166136261>>>0,b=5381>>>0;` +
		`for(var i=0;i<s.length;i++){var c=s.charCodeAt(i);a=Math.imul(a^c,16777619)>>>0;b=(Math.imul(b,33)^c)>>>0;}` +
		`return JSON.stringify({found:true,len:n,h1:a.toString(16),h2:b.toString(16)});}` +
		`catch(e){return JSON.stringify({found:false,error:String(e&&e.message||e)});}})()`
}

type tabWatchProbe struct {
	Found bool   `json:"found"`
	Len   int    `json:"len"`
	H1    string `json:"h1"`
	H2    string `json:"h2"`
	Error string `json:"error"`
}

// readTabWatch is the tabwatch Read port: a digest of the element matching
// want.Selector in the open tab whose URL is want.URL. It never picks another
// tab, a secure tab, a private tab the agent may not read, or a tab still
// loading: those are "not found now", not a read error. The page's own URL is
// checked against want.URL inside the same renderer evaluation as the read.
func (b *browserWiring) readTabWatch(ctx context.Context, want seam.BrowserTabWant) (string, bool, error) {
	b.mu.Lock()
	var handle cef.Handle
	var targetID string
	var generation uint64
	for _, h := range b.tabOrder {
		tab := b.tabs[h]
		if tab == nil || tab.URL != want.URL || tab.Secure || tab.Loading || (tab.Private && !tab.AgentReadable) {
			continue
		}
		handle, targetID, generation = tab.Handle, b.targetID, b.generation
		break
	}
	b.mu.Unlock()
	if handle == 0 || b.adapter == nil {
		return "", false, nil
	}
	probeCtx := quietNativeReads(withBrowserTarget(ctx, browserTargetBinding{handle: handle, targetID: targetID, generation: generation}))
	raw, _, err := b.adapter.nativeRead(probeCtx, nil, tabWatchExpression(want))
	if err != nil {
		return "", false, err
	}
	var probe tabWatchProbe
	if err := json.Unmarshal([]byte(raw), &probe); err != nil {
		return "", false, errors.New("tab watch probe reply is not JSON")
	}
	if probe.Error != "" || !probe.Found {
		return "", false, nil
	}
	return fmt.Sprintf("%d:%s:%s", probe.Len, probe.H1, probe.H2), true, nil
}

// newTabWatch builds the browser side of the browser_tab trigger join. The
// heartbeat runtime's trigger loop hands it the enabled browser_tab want set
// (SetWants); its notice sink is bound after the runtime exists (BindNotify)
// and names the want (url, selector) the notice is for.
func (b *browserWiring) newTabWatch(lifetime context.Context, log *slog.Logger) *tabwatch.Service {
	return tabwatch.New(tabwatch.Config{Lifetime: lifetime, Log: log, Read: b.readTabWatch})
}
