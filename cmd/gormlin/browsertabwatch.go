package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tabwatch"
)

// tabWatchTextLimit bounds the element text a watch hashes: the last 64 KiB of
// the element's text, because a chat appends at its end (and the hash in
// tabwatch never holds page text).
const tabWatchTextLimit = 64 * 1024

// tabWatchExpression is one read-only measurement of the element matching the
// want's selector: text only, no input, no dispatch.
func tabWatchExpression(selector string) string {
	quoted, _ := json.Marshal(selector)
	return `(function(){try{var el=document.querySelector(` + string(quoted) + `);` +
		`if(!el)return JSON.stringify({found:false});` +
		`var t=String(el.innerText||el.textContent||"");` +
		`if(t.length>` + strconv.Itoa(tabWatchTextLimit) + `)t=t.slice(-` + strconv.Itoa(tabWatchTextLimit) + `);` +
		`return JSON.stringify({found:true,text:t});}catch(e){return JSON.stringify({found:false,error:String(e&&e.message||e)});}})()`
}

type tabWatchProbe struct {
	Found bool   `json:"found"`
	Text  string `json:"text"`
	Error string `json:"error"`
}

// readTabWatch is the tabwatch Read port: the text of the element matching
// want.Selector in the open tab whose URL is exactly want.URL. It never picks
// another tab, a secure tab, a private tab the agent may not read, or a tab
// still loading: those are "not found now", not a read error.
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
	raw, _, err := b.adapter.nativeRead(probeCtx, nil, tabWatchExpression(want.Selector))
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
	return probe.Text, true, nil
}

// newTabWatch builds the browser side of the browser_tab trigger join. The
// heartbeat runtime's trigger loop hands it the enabled browser_tab want set
// (SetWants); its notice sink is bound after the runtime exists (BindNotify).
func (b *browserWiring) newTabWatch(lifetime context.Context, log *slog.Logger) *tabwatch.Service {
	return tabwatch.New(tabwatch.Config{Lifetime: lifetime, Log: log, Read: b.readTabWatch})
}
