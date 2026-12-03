//go:build ceftrustedinput && windows

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlin_bugs:591 witness in real CEF, in a throwaway profile (the private
// access witness's temp dir), never the operator's data. A page tab is
// navigated, typed into, searched, zoomed, right-clicked, made to download a
// file and to open a popup; a Home tab is served by the gormlin:// scheme
// handler; another tab's renderer is crashed; a fourth is left alone.
// After each closes, the closed-browser watch must free its browser: every
// CEF callback released the references it was handed. The host then shuts
// down. Build and run like TestBrowserAXTreeWitness:
//
//	out\axwitness.exe '-test.run=^TestBrowserRefsWitness$' '-test.v'

const refsWitnessPage = `<!doctype html><meta charset=utf-8><title>Refs witness %s</title>
<button id="pop" style="position:fixed;left:0;top:0;width:200px;height:120px"
 onclick="window.open('/popup','_blank','popup,width=320,height=240')">Open popup</button>
<p style="margin-top:140px">findme alpha findme beta findme gamma</p>`

// refsWitnessLog prints INFO and above plus the closed-browser watch's and
// the page canvas probe's DEBUG lines, and remembers every message it saw.
type refsWitnessLog struct {
	slog.Handler
	seen *sync.Map
}

func (l refsWitnessLog) Enabled(context.Context, slog.Level) bool { return true }
func (l refsWitnessLog) WithAttrs(attrs []slog.Attr) slog.Handler {
	return refsWitnessLog{l.Handler.WithAttrs(attrs), l.seen}
}
func (l refsWitnessLog) WithGroup(name string) slog.Handler {
	return refsWitnessLog{l.Handler.WithGroup(name), l.seen}
}
func (l refsWitnessLog) Handle(ctx context.Context, record slog.Record) error {
	l.seen.Store(record.Message, true)
	if record.Level < slog.LevelInfo && !strings.HasPrefix(record.Message, "cef.browser.") &&
		!strings.HasPrefix(record.Message, "cef.page_canvas.") {
		return nil
	}
	return l.Handler.Handle(ctx, record)
}

func TestBrowserRefsWitness(t *testing.T) {
	if runPrivateWitnessChild(t) {
		return
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file.bin":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="refs-witness.bin"`)
			fmt.Fprint(w, strings.Repeat("gormlin", 1024))
		case "/popup":
			fmt.Fprint(w, `<!doctype html><title>Refs witness popup</title><p>popup</p>`)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, refsWitnessPage, r.URL.RawQuery)
		}
	}))
	defer server.Close()
	seen := &sync.Map{}
	log := slog.New(refsWitnessLog{slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}), seen})
	slog.SetDefault(log)
	downloads := t.TempDir()
	cef.SetDownloadTarget(func(_ cef.Handle, _ uint32, name string) (string, error) {
		return filepath.Join(downloads, filepath.Base(name)), nil
	})
	t.Cleanup(func() { cef.SetDownloadTarget(nil) })
	w := startPrivateBrowserWitness(t, log)
	ctx, b, host := w.ctx, w.browser, w.host
	waitFor := func(what string, check func() bool) {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); !check(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("did not observe %s", what)
			}
		}
	}
	logged := func(msg string) bool { _, ok := seen.Load(msg); return ok }
	title := func(handle cef.Handle, want string) {
		t.Helper()
		waitFor("title "+want, func() bool {
			result, err := host.ReadContextEval(ctx, handle, nil, `document.title`)
			return err == nil && result.Value == want
		})
	}
	open := func(query string) (string, cef.Handle) {
		t.Helper()
		id, err := b.createTab(ctx, server.URL+"/?"+query, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.switchTab(ctx, id); err != nil {
			t.Fatal(err)
		}
		hold := trackBrowserRef(t, w, query, id)
		title(hold.handle, "Refs witness "+query)
		return id, hold.handle
	}
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}

	keeperID, _ := open("keeper") // stays open, so no close below is the final tab's
	_ = keeperID
	exercisedID, exercised := open("exercised")
	for _, query := range []string{"second", "third"} {
		must("navigate", host.NavigateContext(ctx, exercised, server.URL+"/?"+query))
		title(exercised, "Refs witness "+query)
	}
	must("back", host.BackContext(ctx, exercised))
	title(exercised, "Refs witness second")
	must("reload", host.ReloadContext(ctx, exercised))
	title(exercised, "Refs witness second")
	t.Log("navigated three documents, back and reload")
	// Raw down, char, up for 'a', then Esc (the page keyboard handlers'
	// observed key: a cef.event of kind keyboard).
	for _, key := range []struct{ kind, code, char int32 }{{0, 0x41, 0}, {3, 0x41, 'a'}, {2, 0x41, 0}, {0, 0x1b, 0}, {2, 0x1b, 0}} {
		must("key", host.Key(exercised, key.kind, key.code, 0, 0, uint16(key.char), uint16(key.char)))
	}
	must("find", host.Find(ctx, exercised, "findme", true, false))
	must("find next", host.Find(ctx, exercised, "findme", true, true))
	time.Sleep(300 * time.Millisecond)
	must("stop finding", host.StopFinding(ctx, exercised))
	for _, action := range []string{"in", "in", "reset"} {
		if _, err := host.ZoomContext(ctx, exercised, action, nil); err != nil {
			t.Fatalf("zoom %s: %v", action, err)
		}
	}
	t.Log("keys, find in page and zoom done")
	must("right click", host.ClickContext(ctx, exercised, 400, 300, 2, 1, 0))
	waitFor("the context menu policy receipt", func() bool { return logged("cef.context_menu.policy") })
	t.Log("context menu raised (it closes with its tab)")
	must("download", host.NavigateContext(ctx, exercised, server.URL+"/file.bin"))
	waitFor("the downloaded file", func() bool {
		info, err := os.Stat(filepath.Join(downloads, "refs-witness.bin"))
		return err == nil && info.Size() == 7*1024
	})
	t.Log("download saved")
	must("popup click", host.ClickContext(ctx, exercised, 60, 40, 0, 1, 0))
	var popupID int64
	waitFor("a popup window", func() bool {
		s, err := b.BrowserControl(ctx, seam.BrowserControlEvent{Action: seam.BrowserActionState})
		if err == nil && len(s.Popups) == 1 {
			popupID = s.Popups[0].ID
		}
		return popupID != 0
	})
	if issued, err := host.ClosePagePopup(int(popupID)); err != nil || !issued {
		t.Fatalf("close popup: issued=%t err=%v", issued, err)
	}
	waitFor("the popup to close", func() bool {
		s, err := b.BrowserControl(ctx, seam.BrowserControlEvent{Action: seam.BrowserActionState})
		return err == nil && len(s.Popups) == 0
	})
	t.Log("popup opened and closed")

	crashID, crashed := open("crash")
	must("crash renderer", host.NavigateContext(ctx, crashed, "chrome://crash"))
	waitFor("the crashed renderer's report", func() bool { _, gone := host.RendererGone(crashed); return gone })
	t.Log("renderer crashed and was reported")
	homeID, err := b.createTab(ctx, localBrowserHomeURL, false)
	must("open Home", err)
	waitFor("Home served by the gormlin:// scheme handler", func() bool {
		for _, tab := range b.listToolTabs().Tabs {
			if tab.ID == homeID && !tab.Loading && tab.Title != "" {
				return logged("cef.home.lookup")
			}
		}
		return false
	})
	t.Log("Home tab loaded through the scheme handler")
	controlID, _ := open("control")

	holds := []browserRefHold{}
	for _, tab := range []struct{ label, id string }{
		{"exercised", exercisedID}, {"crashed renderer", crashID}, {"Home", homeID}, {"control (nothing done)", controlID},
	} {
		hold := browserRefHold{label: tab.label, tabID: tab.id}
		b.mu.Lock()
		for h, state := range b.tabs {
			if state.ID == tab.id {
				hold.handle = h
			}
		}
		b.mu.Unlock()
		holds = append(holds, hold)
	}
	closeAndProbeBrowserRefs(t, w, holds...)
}
