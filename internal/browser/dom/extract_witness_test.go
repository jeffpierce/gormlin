package dom

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestExtractWitness runs the one-shot extraction against real pages in
// headless Edge. GORMLIN_DOM_WITNESS=1 runs the local fixtures;
// GORMLIN_DOM_WITNESS_PUBLIC=1 adds one long Wikipedia article and the
// single-page WHATWG HTML spec (each loaded once).
func TestExtractWitness(t *testing.T) {
	if os.Getenv("GORMLIN_DOM_WITNESS") != "1" {
		t.Skip("set GORMLIN_DOM_WITNESS=1 to drive headless Edge")
	}
	server := httptest.NewServer(http.HandlerFunc(witnessFixture))
	defer server.Close()
	page := launchWitnessEdge(t)
	if _, err := page.call("Page.enable", map[string]any{}); err != nil {
		t.Fatal(err)
	}

	page.navigate(t, server.URL+"/nodes")
	witnessText(t, page, "fixture /nodes (150K+ nodes)", "", true)
	witnessElements(t, page, "fixture /nodes elements", "")
	witnessAX(t, page, "fixture /nodes")
	page.rewrite = func(expression string) string {
		return strings.Replace(expression, ",BUDGET_MS=3000,", ",BUDGET_MS=40,", 1)
	}
	witnessText(t, page, "fixture /nodes with budget forced to 40 ms", "", false)
	page.rewrite = nil

	page.navigate(t, server.URL+"/near")
	witnessText(t, page, "fixture /near (~7.9 MB, emoji)", "", true)

	page.navigate(t, server.URL+"/huge")
	witnessText(t, page, "fixture /huge (~11 MB)", "", false)

	page.navigate(t, server.URL+"/scoped")
	witnessText(t, page, "fixture /scoped whole page", "", true)
	witnessText(t, page, "fixture /scoped #thread", "#thread", true)
	witnessText(t, page, "fixture /scoped .item", ".item", true)
	witnessText(t, page, "fixture /scoped #nope", "#nope", false)
	witnessText(t, page, "fixture /scoped ##bad", "##bad", false)
	witnessElements(t, page, "fixture /scoped form", "form")

	if os.Getenv("GORMLIN_DOM_WITNESS_PUBLIC") != "1" {
		return
	}
	page.navigate(t, "https://en.wikipedia.org/wiki/World_War_II")
	witnessText(t, page, "wikipedia World_War_II", "", true)
	witnessElements(t, page, "wikipedia World_War_II elements", "")
	witnessText(t, page, "wikipedia h2 (first of many)", "h2", true)
	witnessText(t, page, "wikipedia .no-such-class", ".no-such-class-xyz", false)
	witnessAX(t, page, "wikipedia World_War_II")

	page.navigate(t, "https://html.spec.whatwg.org/")
	witnessText(t, page, "whatwg html single page", "", true)
	witnessElements(t, page, "whatwg html single page elements", "")
}

func witnessText(t *testing.T, page *cdpPage, label, selector string, wantOK bool) {
	t.Helper()
	page.maxResultUnit, page.evals = 0, 0
	started := time.Now()
	got, err := NativeExtract(context.Background(), page.bridge, ExtractRequest{Kind: ExtractKindText, Selector: selector}, nil)
	elapsed := time.Since(started)
	if err != nil {
		var refused *ExtractError
		if errors.As(err, &refused) {
			t.Logf("WITNESS | %s | refused %s | measured_bytes=%d complete=%v cap=%d visited=%d doc_elements=%d walk_ms=%d match_count=%d | %v",
				label, refused.Code, refused.MeasuredBytes, refused.MeasuredComplete, refused.CapBytes,
				refused.VisitedNodes, refused.DocumentElements, refused.WalkMS, refused.MatchCount, err)
		} else {
			t.Logf("WITNESS | %s | failed %v", label, err)
		}
		if wantOK {
			t.Errorf("%s: %v", label, err)
		}
		return
	}
	reference, referenceMS := page.referenceText(t, selector, false)
	noDepth := -1
	if selector == "" {
		whole, _ := page.referenceText(t, "", true)
		noDepth = len(whole)
	}
	parity := got.Text == reference
	today, todayErr := NativeReadPage(context.Background(), page.bridge, "text", nil)
	prefix := "n/a"
	if selector == "" && todayErr == nil {
		prefix = fmt.Sprint(strings.HasPrefix(got.Text, today.Text))
	}
	t.Logf("WITNESS | %s | ok | text_bytes=%d runes=%d visited=%d doc_elements=%d walk_ms=%d deep_skipped=%d root=%s match_count=%d | "+
		"payload_units=%d chunks=%d transfer_ms=%d max_result_units=%d total_ms=%d | equals_uncapped_textWalk=%v (ref %.0f ms) today_page1_is_prefix=%s no_16_ancestor_rule_bytes=%d",
		label, len(got.Text), len([]rune(got.Text)), got.Stats.VisitedNodes, got.Stats.DocumentElements, got.Stats.WalkMS,
		got.Stats.DeepTextNodesSkipped, got.RootTag, got.MatchCount, got.Stats.PayloadUnits, got.Stats.Chunks,
		got.Stats.TransferMS, page.maxResultUnit, elapsed.Milliseconds(), parity, referenceMS, prefix, noDepth)
	if !parity {
		t.Errorf("%s: extraction (%d bytes) differs from uncapped textWalk (%d bytes)", label, len(got.Text), len(reference))
	}
	if !wantOK {
		t.Errorf("%s: expected a refusal", label)
	}
}

func witnessElements(t *testing.T, page *cdpPage, label, selector string) {
	t.Helper()
	page.maxResultUnit = 0
	got, err := NativeExtract(context.Background(), page.bridge, ExtractRequest{Kind: ExtractKindElements, Selector: selector}, nil)
	if err != nil {
		t.Logf("WITNESS | %s | refused %v", label, err)
		return
	}
	withheld := 0
	for _, element := range got.Elements {
		if element.ValueWithheld != "" {
			withheld++
		}
	}
	t.Logf("WITNESS | %s | ok | elements=%d text_bytes=%d content_bytes=%d visited=%d walk_ms=%d chunks=%d max_result_units=%d | form read=%d withheld=%d reasons=%v elements_withheld=%d",
		label, len(got.Elements), len(got.Text), got.Stats.ContentBytes, got.Stats.VisitedNodes, got.Stats.WalkMS,
		got.Stats.Chunks, page.maxResultUnit, got.FormValues.Read, got.FormValues.Withheld, got.FormValues.WithheldReasons, withheld)
}

func witnessAX(t *testing.T, page *cdpPage, label string) {
	t.Helper()
	raw, err := page.call("Accessibility.getFullAXTree", map[string]any{})
	if err != nil {
		t.Errorf("WITNESS | %s AX | %v", label, err)
		return
	}
	got, err := ParseAccessibilityFull(context.Background(), raw, page.context, "u", "t", "")
	if err != nil {
		t.Logf("WITNESS | %s AX | refused %v", label, err)
		return
	}
	_, scopedErr := ParseAccessibilityFull(context.Background(), raw, page.context, "u", "t", "main")
	t.Logf("WITNESS | %s AX | ok | nodes=%d (old cap 2000) content_bytes=%d raw_bytes=%d parse_ms=%d | selector refusal: %v",
		label, len(got.Nodes), got.ContentBytes, got.RawBytes, got.ParseMS, scopedErr)
}

func witnessFixture(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString("<!doctype html><html><head><title>fixture</title></head><body>")
	switch r.URL.Path {
	case "/nodes": // 4 nodes per row: div, span, two text nodes
		b.WriteString("<main>")
		for i := 0; i < 40000; i++ {
			fmt.Fprintf(&b, "<div><span>row %d</span> body text %d</div>", i, i)
		}
		b.WriteString("</main>")
	case "/near", "/huge":
		rows := 850
		if r.URL.Path == "/huge" {
			rows = 1200
		}
		unit := strings.Repeat("plain words héllo wörld 😀 ", 300) // 9,300 bytes
		b.WriteString("<article>")
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&b, "<p>%d %s</p>", i, unit)
		}
		b.WriteString("</article>")
	case "/scoped":
		b.WriteString(`<nav>menu text</nav><div id="thread"><p>first message</p><p>second message 😀</p></div>`)
		b.WriteString(`<div class="item">one</div><div class="item">two</div><div class="item">three</div>`)
		b.WriteString(`<form><input name="q" value="visible query"><input type="password" value="hunter2">` +
			`<input type="hidden" value="tok"><input autocomplete="one-time-code" value="123456">` +
			`<input autocomplete="cc-number" value="4111"><textarea>draft text</textarea><button>Send</button></form>`)
		b.WriteString(strings.Repeat("<div>", 20) + "deep text" + strings.Repeat("</div>", 20))
	}
	b.WriteString("</body></html>")
	_, _ = w.Write([]byte(b.String()))
}
