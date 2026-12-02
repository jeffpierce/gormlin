package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/browser/capture"
	"github.com/jeffpierce/gormlin/internal/browser/dom"
)

// witnessDOM is the Family's DOM port over one Edge tab: the production
// extraction (dom.NativeExtract, dom.ParseAccessibilityFull) with Edge as the
// evaluator. owner plays the tab's target ("tab:N" visible, "headless:N").
type witnessDOM struct {
	mu    sync.Mutex
	tab   *cdpTab
	owner string
}

func (d *witnessDOM) current() (*cdpTab, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tab, d.owner
}

func (d *witnessDOM) SnapshotOwner(context.Context) (string, error) {
	_, owner := d.current()
	return owner, nil
}

func (d *witnessDOM) ExtractPage(ctx context.Context, req dom.ExtractRequest) (string, dom.Extraction, error) {
	tab, owner := d.current()
	page, err := dom.NativeExtract(ctx, tab.bridge, req, nil)
	return owner, page, err
}

// witnessAXCap mirrors internal/browser/cef/ax_read.go observedReadByteLimit.
const witnessAXCap = 48 << 20

func (d *witnessDOM) ExtractAccessibility(ctx context.Context) (string, dom.AccessibilityExtraction, error) {
	tab, owner := d.current()
	// Stages and budget as cmd/gormlin/browser_accessibility.go applies them.
	meta, err := tab.evaluate(`JSON.stringify([String(location.href),String(document.title)])`)
	if err != nil {
		return "", dom.AccessibilityExtraction{}, &ReadStageError{Stage: "page_metadata", Err: err}
	}
	raw, err := tab.callWithin("Accessibility.getFullAXTree", map[string]any{}, AccessibilityReadBudget)
	if err != nil {
		return "", dom.AccessibilityExtraction{}, &ReadStageError{Stage: "computed_tree", Err: err}
	}
	if len(raw) > witnessAXCap {
		return "", dom.AccessibilityExtraction{}, &witnessReadError{code: "result_too_large", observed: len(raw), limit: witnessAXCap}
	}
	var parts [2]string
	_ = json.Unmarshal([]byte(meta), &parts)
	url, title := parts[0], parts[1]
	tab.mu.Lock()
	readContext := tab.context
	tab.mu.Unlock()
	tree, err := dom.ParseAccessibilityFull(ctx, raw, readContext, url, title, "")
	return owner, tree, err
}

func (d *witnessDOM) Snapshot(context.Context) ([]SnapshotElement, error) {
	return nil, errors.New("witness: unused")
}
func (d *witnessDOM) Text(context.Context) (string, error) { return "", errors.New("witness: unused") }

func (d *witnessDOM) ResolveTarget(ctx context.Context, selector string) (Target, error) {
	tab, _ := d.current()
	target, err := dom.NativeResolveTarget(ctx, tab.bridge, selector)
	if err != nil {
		return Target{}, err
	}
	return Target{Rect: Rect{X: float64(target.Rect.X), Y: float64(target.Rect.Y), Width: float64(target.Rect.Width),
		Height: float64(target.Rect.Height)}, Hazard: target.Hazard, Reason: target.Reason, Context: target.Context,
		URL: target.URL, Title: target.Title, ObservedAt: target.ObservedAt}, nil
}

// witnessHost delivers clicks as CDP mouse input; nothing else is used.
type witnessHost struct{ dom *witnessDOM }

func (h witnessHost) mouse(kind string, x, y float64, clicks int) error {
	tab, _ := h.dom.current()
	_, err := tab.call("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": x, "y": y, "button": "left", "clickCount": clicks})
	return err
}
func (h witnessHost) MouseMove(_ context.Context, x, y float64) error {
	return h.mouse("mouseMoved", x, y, 0)
}
func (h witnessHost) MouseClick(_ context.Context, x, y float64) error {
	if err := h.mouse("mousePressed", x, y, 1); err != nil {
		return err
	}
	return h.mouse("mouseReleased", x, y, 1)
}
func (witnessHost) Navigate(context.Context, string) error       { return errors.New("unused") }
func (witnessHost) Back(context.Context) error                   { return errors.New("unused") }
func (witnessHost) Forward(context.Context) error                { return errors.New("unused") }
func (witnessHost) Reload(context.Context) error                 { return errors.New("unused") }
func (witnessHost) Eval(context.Context, string) (string, error) { return "", errors.New("unused") }
func (witnessHost) MouseWheel(context.Context, float64, float64, float64, float64) error {
	return errors.New("unused")
}
func (witnessHost) Key(context.Context, KeyEvent) error { return errors.New("unused") }
func (witnessHost) Capture(context.Context) (capture.Result, error) {
	return capture.Result{}, errors.New("unused")
}
func (witnessHost) Events() <-chan HostEvent { return nil }
func (witnessHost) HWND() uintptr            { return 0 }

// readWitnessFixture serves the local pages. Every body line carries the
// marker ZQXMARK so the log check can prove no page text reached the log.
func readWitnessFixture(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString("<!doctype html><html><head><title>fixture " + r.URL.Path + "</title></head><body>")
	switch r.URL.Path {
	case "/big": // ~520K UTF-16 units, emoji in every row, a 40-deep section
		b.WriteString("<article>")
		for i := 0; i < 5000; i++ {
			fmt.Fprintf(&b, "<p>P%05d ZQXMARK lorem ipsum dolor sit amet \U0001F600 consectetur adipiscing elit sed do eiusmod tempor %05d.</p>", i, i)
		}
		b.WriteString(strings.Repeat("<div>", 40) + "DEEPTEXT ZQXMARK forty ancestors down" + strings.Repeat("</div>", 40))
		b.WriteString("</article>")
	case "/chat": // 3000 messages, then one more every 200 ms (same document)
		b.WriteString(`<nav>channels ZQXMARK</nav><main><div id="thread">`)
		for i := 0; i < 3000; i++ {
			fmt.Fprintf(&b, `<div class="msg">m%05d ZQXMARK said something about the build at step %d.</div>`, i, i)
		}
		b.WriteString(`</div></main><script>var n=3000;setInterval(function(){var d=document.createElement("div");d.className="msg";` +
			`d.textContent="m"+String(n).padStart(5,"0")+" ZQXMARK said something about the build at step "+n+".";n++;` +
			`document.getElementById("thread").appendChild(d);},200);</script>`)
	case "/scoped":
		b.WriteString(`<nav>menu ZQXMARK</nav><div id="thread"><p>first message ZQXMARK</p><p>second message</p></div>`)
		b.WriteString(`<div class="item">one ZQXMARK</div><div class="item">two</div><div class="item">three</div>`)
	case "/huge": // ~9.6 MB of text
		unit := strings.Repeat("plain words ZQXMARK h\u00e9llo w\u00f6rld \U0001F600 ", 300)
		b.WriteString("<article>")
		for i := 0; i < 1000; i++ {
			fmt.Fprintf(&b, "<p>%d %s</p>", i, unit)
		}
		b.WriteString("</article>")
	case "/near": // ~6.3 MB: a large walk for the liveness check
		unit := strings.Repeat("plain words ZQXMARK h\u00e9llo w\u00f6rld ", 300)
		b.WriteString("<article>")
		for i := 0; i < 700; i++ {
			fmt.Fprintf(&b, "<p>%d %s</p>", i, unit)
		}
		b.WriteString("</article>")
	case "/elements": // 3000 links + 1000 buttons
		for i := 0; i < 3000; i++ {
			fmt.Fprintf(&b, `<a href="/x%d">link %d ZQXMARK</a> `, i, i)
		}
		for i := 0; i < 1000; i++ {
			fmt.Fprintf(&b, `<button>button %d</button>`, i)
		}
	case "/other":
		b.WriteString(`<main><p>other tab ZQXMARK</p><button id="go" style="position:fixed;left:20px;top:20px;width:120px;height:40px" ` +
			`onclick="this.textContent='clicked '+(++window.c||(window.c=1))">go</button></main>`)
	}
	b.WriteString("</body></html>")
	_, _ = w.Write([]byte(b.String()))
}
