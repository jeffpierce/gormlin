package browser

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
)

func (w *readWitness) refusal(label string, f *Family, args map[string]any) {
	c := dispatch(w.t, w.logs, f, args)
	info, _ := levels(c.lines)
	w.logf("(v) %s | error %v | logs: %s", label, c.err, info)
	if c.err == nil {
		w.t.Errorf("(v) %s: expected a refusal", label)
	}
}

// (v) stale and invalid cursors.
func (w *readWitness) cursorRefusals(tab *cdpTab, f *Family) {
	t := w.t
	tab.navigate(t, w.server.URL+"/scoped")
	small := dispatch(t, w.logs, f, map[string]any{"action": "read_page", "limit": 10})
	// The production hook (cmd/gormlin browser_readsnap.go) calls Invalidate on
	// a main-frame document commit; the witness calls it on its own navigate.
	tab.navigate(t, w.server.URL+"/big")
	w.store.Invalidate("tab:1", readsnap.ReasonNavigated)
	w.refusal("cursor after navigation", f, map[string]any{"action": "read_page", "cursor": small.str("next_cursor")})

	fresh := dispatch(t, w.logs, f, map[string]any{"action": "read_page"})
	w.clock.advance(11 * time.Minute)
	w.refusal("cursor after 11 idle minutes (fake clock)", f, map[string]any{"action": "read_page", "cursor": fresh.str("next_cursor")})

	fresh = dispatch(t, w.logs, f, map[string]any{"action": "read_page"})
	cursor := fresh.str("next_cursor")
	forged := cursor[:len(cursor)-2] + map[bool]string{true: "AA", false: "BB"}[!strings.HasSuffix(cursor, "AA")]
	w.refusal("forged cursor (signature edited)", f, map[string]any{"action": "read_page", "cursor": forged})
	w.refusal("garbage cursor", f, map[string]any{"action": "read_page", "cursor": "not-a-cursor"})
	w.refusal("text cursor with format=elements", f, map[string]any{"action": "read_page", "format": "elements", "cursor": cursor})

	held := dispatch(t, w.logs, f, map[string]any{"action": "read_page"})
	for i := 0; i < 4; i++ {
		dispatch(t, w.logs, f, map[string]any{"action": "read_page"})
	}
	w.refusal("cursor of the 1st of 5 snapshots on one tab (4 per owner)", f, map[string]any{"action": "read_page", "cursor": held.str("next_cursor")})
	held = dispatch(t, w.logs, f, map[string]any{"action": "read_page"})
	w.store.Invalidate("tab:1", readsnap.ReasonClosed)
	w.refusal("cursor after tab close", f, map[string]any{"action": "read_page", "cursor": held.str("next_cursor")})
	w.refusal("cursor plus from_end", f, map[string]any{"action": "read_page", "cursor": held.str("next_cursor"), "from_end": true})
	w.refusal("selector on read_accessibility_tree", f, map[string]any{"action": "read_accessibility_tree", "selector": "main"})
}

// (vi) elements past 256 and the accessibility tree past 2,000 nodes.
func (w *readWitness) itemsPaging(tab *cdpTab, f *Family) {
	t := w.t
	tab.navigate(t, w.server.URL+"/elements")
	for _, base := range []map[string]any{{"action": "read_page", "format": "elements"}, {"action": "read_accessibility_tree"}} {
		first := dispatch(t, w.logs, f, base)
		if first.err != nil {
			t.Fatalf("(vi) %v: %v", base, first.err)
		}
		key := "content"
		if base["action"] == "read_accessibility_tree" {
			key = "nodes"
		}
		pages := pageAll(t, w.logs, f, base, first, "next_cursor")
		count, unique, contiguousOK, at := 0, map[string]bool{}, true, 0
		for _, page := range pages {
			if page.num("position") != at {
				contiguousOK = false
			}
			at = page.num("end")
			for _, item := range page.items(key) {
				raw, _ := json.Marshal(item)
				unique[string(raw)] = true
				count++
			}
		}
		info, _ := levels(first.lines)
		w.logf("(vi) %v | total_items=%d served_items=%d distinct=%d pages=%d first_page=%d contiguous=%v source_node_count=%v | logs: %s",
			base, first.num("total_items"), count, len(unique), len(pages), first.num("page_size"), contiguousOK, first.payload["source_node_count"], info)
		if count != first.num("total_items") || !contiguousOK {
			t.Errorf("(vi) %v: items paging lost or repeated items", base)
		}
	}
	elements := dispatch(t, w.logs, f, map[string]any{"action": "read_page", "format": "elements", "limit": 5})
	w.refusal("elements cursor to read_accessibility_tree", f, map[string]any{"action": "read_accessibility_tree", "cursor": elements.str("next_cursor")})
}

// (vii) the headless worker path: a family like the headless lease's, on its
// own page, sharing the one store.
func (w *readWitness) headlessPath(visible *Family) {
	t := w.t
	tab := w.edge.openTab(t, "h")
	f, _ := w.family(tab, "headless:3")
	tab.navigate(t, w.server.URL+"/chat")
	tail := dispatch(t, w.logs, f, map[string]any{"action": "read_page", "selector": "#thread", "from_end": true, "limit": 5000})
	back := dispatch(t, w.logs, f, map[string]any{"action": "read_page", "cursor": tail.str("prev_cursor")})
	w.logf("(vii) headless family | tail position=%d end=%d total=%d | prev position=%d end=%d contiguous=%v err=%v",
		tail.num("position"), tail.num("end"), tail.num("total_chars"), back.num("position"), back.num("end"),
		back.num("end") == tail.num("position"), back.err)
	w.refusal("headless cursor used by the visible family", visible, map[string]any{"action": "read_page", "cursor": tail.str("prev_cursor")})
}

// (viii) another tab's read and click answer while a large snapshot is taken.
func (w *readWitness) siblingLiveness(tab *cdpTab, f *Family) {
	t := w.t
	tab.navigate(t, w.server.URL+"/near")
	other := w.edge.openTab(t, "b")
	fb, _ := w.family(other, "tab:2")
	other.navigate(t, strings.Replace(w.server.URL, "127.0.0.1", "localhost", 1)+"/other")
	var wg sync.WaitGroup
	var big witnessCall
	var bigStart, bigEnd time.Time
	wg.Add(1)
	go func() {
		defer wg.Done()
		bigStart = time.Now()
		big = dispatch(t, w.logs, f, map[string]any{"action": "read_page"})
		bigEnd = time.Now()
	}()
	time.Sleep(40 * time.Millisecond)
	readStart := time.Now()
	read := dispatch(t, w.logs, fb, map[string]any{"action": "read_page"})
	readEnd := time.Now()
	click := dispatch(t, w.logs, fb, map[string]any{"action": "click_selector", "selector": "#go"})
	clickEnd := time.Now()
	wg.Wait()
	label, _ := other.evaluate(`document.getElementById("go").textContent`)
	w.logf("(viii) big /near read: %d ms, total_chars=%d err=%v | other tab read started +%d ms, took %d ms, err=%v | click took %d ms err=%v, button now %q | both done before big read ended: %v",
		bigEnd.Sub(bigStart).Milliseconds(), big.num("total_chars"), big.err, readStart.Sub(bigStart).Milliseconds(),
		readEnd.Sub(readStart).Milliseconds(), read.err, clickEnd.Sub(readEnd).Milliseconds(), click.err, label, clickEnd.Before(bigEnd))
}

// Public pages: Wikipedia World_War_II and Unicode (16-ancestor fix, a11y) and
// the WHATWG spec (walk budget, size limits). Each is loaded once per run.
func (w *readWitness) publicPages(tab *cdpTab, f *Family) {
	t := w.t
	for _, url := range []string{"https://en.wikipedia.org/wiki/World_War_II", "https://en.wikipedia.org/wiki/Unicode"} {
		tab.navigate(t, url)
		full, err := dom.NativeExtract(context.Background(), tab.bridge, dom.ExtractRequest{Kind: dom.ExtractKindText}, nil)
		if err != nil {
			t.Fatalf("%s extraction: %v", url, err)
		}
		dropped, _ := tab.evaluate(`(function(){var root=document.querySelector(` + jsQuote(full.RootTag) + `)||document.body,n=0,b=0,w=document.createTreeWalker(root,4);` +
			`function vis(e){for(;e;e=e.parentElement){var t=e.tagName.toLowerCase();if(t==="script"||t==="style"||t==="noscript"||t==="template")return false;var s=getComputedStyle(e);if(s.display==="none"||s.visibility==="hidden")return false;}return true;}` +
			`for(var x;(x=w.nextNode());){var v=String(x.nodeValue||"").replace(/\s+/g," ").trim();if(!v)continue;var d=0;for(var e=x.parentElement;e;e=e.parentElement)d++;if(d>16&&vis(x.parentElement)){n++;b+=new TextEncoder().encode(v).length;}}return n+" nodes, "+b+" bytes";})()`)
		first := dispatch(t, w.logs, f, map[string]any{"action": "read_page", "limit": 100000})
		pages := pageAll(t, w.logs, f, map[string]any{"action": "read_page"}, first, "next_cursor")
		_, ok := contiguous(pages)
		info, _ := levels(first.lines)
		w.logf("PUBLIC %s text | text_bytes=%d deep_text_nodes_skipped=%d walk_ms=%d visited=%d root=%s | deep text (>16 element ancestors, visible) now included, which the old rule dropped: %s | "+
			"tool: total_chars=%d pages@100000=%d contiguous=%v | logs: %s", url, len(full.Text), full.Stats.DeepTextNodesSkipped, full.Stats.WalkMS,
			full.Stats.VisitedNodes, full.RootTag, dropped, first.num("total_chars"), len(pages), ok, info)
		if full.Stats.DeepTextNodesSkipped != 0 {
			t.Errorf("%s: deep text still skipped", url)
		}
		if strings.Contains(url, "World_War_II") {
			ax := dispatch(t, w.logs, f, map[string]any{"action": "read_accessibility_tree", "from_end": true})
			w.logf("PUBLIC wikipedia WWII a11y | total_items=%d source_node_count=%v last page position=%d end=%d err=%v",
				ax.num("total_items"), ax.payload["source_node_count"], ax.num("position"), ax.num("end"), ax.err)
		}
	}

	tab.navigate(t, "https://html.spec.whatwg.org/")
	for _, args := range []map[string]any{{"action": "read_page", "from_end": true}, {"action": "read_page", "format": "elements"}, {"action": "read_accessibility_tree"}} {
		c := dispatch(t, w.logs, f, args)
		served := findLog(c.lines, "browser read served")
		info, _ := levels(c.lines)
		w.logf("PUBLIC whatwg %v | %d ms total_chars=%d total_items=%d err=%v | walk_ms=%v visited_nodes=%v snapshot_content_bytes=%v | logs: %s",
			args, c.ms, c.num("total_chars"), c.num("total_items"), c.err, served["walk_ms"], served["visited_nodes"], served["snapshot_content_bytes"], info)
	}
}
func jsQuote(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}
