//go:build ceftrustedinput && (windows || linux)

package cef

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

type pageDebugProbeLog struct {
	slog.Handler
	records chan slog.Record
}

func (h pageDebugProbeLog) Handle(ctx context.Context, r slog.Record) error {
	switch r.Message {
	case "cef.page_console.message", "cef.page_navigation", "cef.page_request.failed":
		select {
		case h.records <- r.Clone():
		default:
		}
	}
	return h.Handler.Handle(ctx, r)
}

// Run alone with -tags ceftrustedinput and the pinned CEF runtime, as this
// process owns one native CEF lifetime (see the package's TestMain).
func TestHostPageDebugResourceCallbacks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<iframe src="/redirect"></iframe><script>
				console.warn("page-debug probe");
				fetch("/declined").catch(() => {});
				fetch("/disconnect").catch(() => {});
			</script>`)
		case "/redirect":
			http.Redirect(w, r, "/frame", http.StatusFound)
		case "/frame":
			w.WriteHeader(http.StatusNoContent)
		case "/declined":
			w.WriteHeader(http.StatusTeapot)
		case "/disconnect":
			h, ok := w.(http.Hijacker)
			if !ok {
				t.Error("test server cannot hijack the connection")
				return
			}
			conn, _, err := h.Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	// Windows CEF can hold BrowserMetrics open until the test process exits.
	root := os.Getenv(trustedInputProbeRootEnv)
	if root == "" {
		root = t.TempDir()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	records := make(chan slog.Record, 128)
	sink := pageDebugProbeLog{Handler: slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}), records: records}
	logging := diag.New(sink)
	logging.SetModules([]string{"browser"})
	host, err := Start(ctx, Options{Title: "Page debug callback probe", CachePath: filepath.Join(root, "content"),
		LogPath: filepath.Join(root, "cef.log"), Log: slog.New(logging)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeCtx, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err := host.Shutdown(closeCtx); err != nil {
			t.Error(err)
		}
	}()
	if _, err := host.CreateShellWindow("about:blank", Rect{X: 40, Y: 40, W: 800, H: 600}, false); err != nil {
		t.Fatal(err)
	}
	handle, err := host.CreateBrowser(server.URL, Rect{W: 640, H: 480})
	if err != nil {
		t.Fatal(err)
	}

	var console, redirect, httpFailure, networkFailure bool
	for !console || !redirect || !httpFailure || !networkFailure {
		select {
		case r := <-records:
			values := make(map[string]any)
			r.Attrs(func(a slog.Attr) bool {
				values[a.Key] = a.Value.Any()
				return true
			})
			if values["handle"] != handle {
				continue
			}
			switch {
			case r.Message == "cef.page_console.message" && values["text"] == "page-debug probe":
				console = values["console_level"] == "warning" && values["untrusted"] == true
			case r.Message == "cef.page_navigation" && values["url"] == server.URL+"/frame" && values["phase"] == "redirect":
				redirect = values["main_frame"] == false && values["http_status"] == int64(http.StatusFound)
			case r.Message == "cef.page_request.failed" && values["url"] == server.URL+"/declined":
				httpFailure = values["http_status"] == int64(http.StatusTeapot)
			case r.Message == "cef.page_request.failed" && values["url"] == server.URL+"/disconnect":
				code, _ := values["error_code"].(int64)
				networkFailure = values["status"] == "failed" && code != 0
			}
		case <-ctx.Done():
			t.Fatalf("CEF callback evidence: console=%t subframe redirect=%t HTTP failure=%t network failure=%t",
				console, redirect, httpFailure, networkFailure)
		}
	}
}
