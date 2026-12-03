//go:build ceftrustedinput && windows

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// gormlin_bugs:584 witness in real CEF (no CDP): read_accessibility_tree on a
// page whose DevTools session already carried the UA-CH branding methods, as
// every page of the running app does. It runs in a throwaway profile (the
// private access witness's temp dir), never the operator's data:
//
//	$env:CGO_CFLAGS = "-I<pinned CEF SDK root>"
//	go test -tags ceftrustedinput -c -o out\axwitness.exe ./cmd/gormlin
//	$env:GORMLIN_CEF_RELEASE_DIR = "<the cef folder tools\build.ps1 stages beside its exe>"
//	out\axwitness.exe '-test.run=^TestBrowserAXTreeWitness$' '-test.v'
//
// GORMLIN_AX_WITNESS_BIG_URL replaces the generated huge page (for example
// https://html.spec.whatwg.org/).

const axWitnessPage = `<!doctype html><meta charset=utf-8><title>AX witness</title>
<h1>Accessibility witness</h1><nav><a href="#one">First link</a> <a href="#two">Second link</a></nav>
<main><button>Press me</button><label>Name <input value="x"></label>
<ul><li>Alpha</li><li>Beta</li><li>Gamma</li><li>Delta</li></ul></main>`

// axWitnessLog prints INFO and above plus the AX and branding DEBUG receipts,
// and reports each page's UA-CH override outcome.
type axWitnessLog struct {
	slog.Handler
	branded chan<- string
}

func (l axWitnessLog) Enabled(context.Context, slog.Level) bool { return true }
func (l axWitnessLog) WithAttrs(attrs []slog.Attr) slog.Handler {
	return axWitnessLog{l.Handler.WithAttrs(attrs), l.branded}
}
func (l axWitnessLog) WithGroup(name string) slog.Handler {
	return axWitnessLog{l.Handler.WithGroup(name), l.branded}
}
func (l axWitnessLog) Handle(ctx context.Context, record slog.Record) error {
	if strings.HasPrefix(record.Message, "browser UA-CH override") {
		select {
		case l.branded <- record.Message:
		default:
		}
	}
	if record.Level < slog.LevelInfo && !strings.HasPrefix(record.Message, "cef.ax") &&
		!strings.HasPrefix(record.Message, "browser UA-CH") && record.Message != "browser accessibility tree observed" {
		return nil
	}
	return l.Handler.Handle(ctx, record)
}

func writeAXWitnessBigPage(w http.ResponseWriter) {
	out := bufio.NewWriter(w)
	fmt.Fprint(out, `<!doctype html><meta charset=utf-8><title>AX witness big</title><h1>Big</h1><ol>`)
	for i := 0; i < 60000; i++ {
		fmt.Fprintf(out, `<li><a href="#s%d">Section %d</a> paragraph text %d</li>`, i, i, i)
	}
	fmt.Fprint(out, `</ol>`)
	out.Flush()
}

var axWitnessCursor = regexp.MustCompile(`"next_cursor":\s*"([^"]+)"`)

func TestBrowserAXTreeWitness(t *testing.T) {
	if runPrivateWitnessChild(t) {
		return
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/big" {
			writeAXWitnessBigPage(w)
			return
		}
		fmt.Fprint(w, axWitnessPage)
	}))
	defer server.Close()
	branded := make(chan string, 16)
	log := slog.New(axWitnessLog{slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}), branded})
	slog.SetDefault(log)
	w := startPrivateBrowserWitness(t, log)
	ctx, b := w.ctx, w.browser
	family := &browsertools.Family{
		Host: b.adapter, DOM: cefDOM{hostAdapter: b.adapter, wiring: b}, BeginAction: b.beginBrowserAgentAction,
		GuardTarget: b.guardAgentTarget, ListTabs: b.listToolTabs,
	}
	call := func(arguments string) (string, error) {
		result, err := family.Dispatch(ctx, tools.ToolCall{ID: string(seam.NewOpaqueID()), Arguments: []byte(arguments)})
		return result.Content, err
	}
	open := func(url string) string {
		t.Helper()
		id, err := b.createTab(ctx, url, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.switchTab(ctx, id); err != nil {
			t.Fatal(err)
		}
		// The live condition: Gormlin's UA-CH branding has already executed
		// its DevTools methods (ids 0x50000001..) on this page's session.
		select {
		case outcome := <-branded:
			t.Logf("page DevTools session before the read: %s", outcome)
		case <-time.After(20 * time.Second):
			t.Fatal("no UA-CH override outcome: the page's DevTools branding session did not run")
		}
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			for _, tab := range b.listToolTabs().Tabs {
				if tab.ID == id && !tab.Loading && tab.Title != "" {
					t.Logf("tab loaded: %q", tab.Title)
					return id
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("tab %s did not finish loading %s", id, url)
			}
		}
	}

	axTab := open(server.URL + "/")
	started := time.Now()
	content, err := call(`{"action":"read_accessibility_tree","limit":5}`)
	if err != nil {
		t.Fatalf("read_accessibility_tree on a small real page (%d ms): %v", time.Since(started).Milliseconds(), err)
	}
	if !strings.Contains(content, "Accessibility witness") || !strings.Contains(content, `"total_items"`) {
		t.Fatalf("tree page is missing the document's nodes: %s", content)
	}
	match := axWitnessCursor.FindStringSubmatch(content)
	if match == nil {
		t.Fatalf("a 5-node page of a larger tree has no next_cursor: %s", content)
	}
	t.Logf("fresh tree page served in %d ms: %d bytes", time.Since(started).Milliseconds(), len(content))
	next, err := call(`{"action":"read_accessibility_tree","cursor":"` + match[1] + `"}`)
	if err != nil || !strings.Contains(next, `"served_from":"snapshot"`) {
		t.Fatalf("cursor page of the same snapshot: err=%v content=%s", err, next)
	}
	t.Log("cursor page served from the same snapshot")
	// The screenshot shares the native submission path (shim_ax_read.c).
	b.mu.Lock()
	handle := b.activeHandle
	b.mu.Unlock()
	if shot, err := w.host.CaptureRenderer(ctx, handle); err != nil || shot.Width <= 0 {
		t.Fatalf("viewport screenshot through the same DevTools observer: %v", err)
	}
	t.Log("viewport screenshot through the same DevTools observer succeeded")
	axRef := trackBrowserRef(t, w, "AX read and screenshot", axTab)
	controlRef := trackBrowserRef(t, w, "control (no AX read)", open(server.URL+"/?control"))

	big := os.Getenv("GORMLIN_AX_WITNESS_BIG_URL")
	if big == "" {
		big = server.URL + "/big"
	}
	open(big)
	started = time.Now()
	content, err = call(`{"action":"read_accessibility_tree"}`)
	elapsed := time.Since(started).Milliseconds()
	var typed *browsertools.Error
	switch {
	case err == nil:
		t.Logf("huge page %s: whole tree served in %d ms (%d bytes)", big, elapsed, len(content))
	case errors.As(err, &typed) && (typed.Code == browsertools.CodeTimeBudget || typed.Code == browsertools.CodeSizeLimit):
		t.Logf("huge page %s: typed refusal in %d ms: %s: %s", big, elapsed, typed.Code, typed.Message)
	default:
		t.Fatalf("huge page %s: untyped or unexpected refusal in %d ms: %v", big, elapsed, err)
	}
	// The huge page stays open, so neither close is the final-tab Home.
	closeAndProbeBrowserRefs(t, w, axRef, controlRef)
	logAXBrowserRefs(t, w)
}
