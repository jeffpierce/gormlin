//go:build ceftrustedinput && (windows || linux)

package cef

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestHostBrowserBranding needs a real CEF runtime. Run this test alone
// since the other gated tests also own the process's one CEF lifetime.
func TestHostBrowserBranding(t *testing.T) {
	mode := os.Getenv("GORMLIN_CEF_BRANDING_PROBE")
	if mode == "" {
		for _, variant := range []string{"stock", "full", "page"} {
			t.Run(variant, func(t *testing.T) {
				// Chromium on Windows keeps BrowserMetrics open until process
				// exit, so the parent owns cleanup after the witness exits.
				run := exec.Command(os.Args[0], "-test.run=TestHostBrowserBranding", "-test.v")
				run.Env = append(os.Environ(), "GORMLIN_CEF_BRANDING_PROBE="+variant,
					"GORMLIN_CEF_BRANDING_ROOT="+t.TempDir())
				out, err := run.CombinedOutput()
				t.Logf("%s", out)
				if err != nil {
					t.Fatal(err)
				}
			})
		}
		return
	}
	if mode == "stock" {
		brandingBuildVersion = ""
	}
	brandingFullOverride = mode == "full"
	headers := make(chan struct {
		path string
		data http.Header
	}, 16)
	crossServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-CH", "Sec-CH-UA-Arch, Sec-CH-UA-Bitness, Sec-CH-UA-Full-Version-List, Sec-CH-UA-Model, Sec-CH-UA-Platform-Version, Sec-CH-UA-WoW64, Sec-CH-UA-Form-Factors")
		if r.URL.Path == "/cross-frame" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<!doctype html><script>"+brandingProbeMetadata+
				"readBranding().then(value => {parent.postMessage({source:'brand',value}, '*'); fetch('/cross-headers')});"+"</script>")
		} else if r.URL.Path == "/cross-headers" {
			w.WriteHeader(http.StatusNoContent)
		} else {
			http.NotFound(w, r)
			return
		}
		headers <- struct {
			path string
			data http.Header
		}{r.URL.Path, r.Header.Clone()}
	}))
	defer crossServer.Close()
	crossServerURL := strings.Replace(crossServer.URL, "127.0.0.1", "localhost", 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-CH", "Sec-CH-UA-Arch, Sec-CH-UA-Bitness, Sec-CH-UA-Full-Version-List, Sec-CH-UA-Model, Sec-CH-UA-Platform-Version, Sec-CH-UA-WoW64, Sec-CH-UA-Form-Factors")
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			hash := sha256.Sum256([]byte(brandingProbeSRIWorkerSource))
			page := strings.Replace(brandingProbePage, "__CROSS_FRAME_URL__",
				crossServerURL+"/cross-frame", 1)
			page = strings.Replace(page, "__WORKER_SOURCE__",
				strconv.Quote(brandingProbeInlineWorkerSource), 1)
			page = strings.Replace(page, "__INTEGRITY__",
				"sha256-"+base64.StdEncoding.EncodeToString(hash[:]), 1)
			fmt.Fprint(w, page)
		case "/dedicated.js":
			w.Header().Set("Content-Type", "text/javascript")
			body := []byte(brandingProbeWorkerSource)
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			_, _ = w.Write(body)
		case "/module.js":
			w.Header().Set("Content-Type", "text/javascript")
			body := []byte(brandingProbeModuleSource)
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			_, _ = w.Write(body)
		case "/integrity.js":
			w.Header().Set("Content-Type", "text/javascript")
			body := []byte(brandingProbeSRIWorkerSource)
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			_, _ = w.Write(body)
		case "/chunked.js":
			w.Header().Set("Content-Type", "text/javascript")
			w.(http.Flusher).Flush()
			_, _ = fmt.Fprint(w, brandingProbeWorkerSource)
		case "/imported.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = fmt.Fprint(w, brandingProbeImportSource)
		case "/shared.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = fmt.Fprint(w, brandingProbeSharedSource)
		case "/frame":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<!doctype html><script>"+brandingProbeMetadata+"</script>")
		case "/service.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, brandingProbeMetadata+`
self.addEventListener('message', event => event.waitUntil(
  readBranding().then(value => event.ports[0].postMessage(value))));`)
		case "/headers":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
			return
		}
		headers <- struct {
			path string
			data http.Header
		}{r.URL.Path, r.Header.Clone()}
	}))
	defer server.Close()

	root := os.Getenv("GORMLIN_CEF_BRANDING_ROOT")
	if root == "" {
		t.Fatal("missing probe data directory")
	}
	for _, dir := range []string{"artifacts", "objects"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := ConfigureShellResources("gormlin-artifacts", filepath.Join(root, "artifacts"), filepath.Join(root, "objects")); err != nil {
		t.Fatalf("configure shell resources: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	host, err := Start(ctx, Options{
		Title:     "Gormlin branding probe",
		CachePath: filepath.Join(root, "cef-content"),
		LogPath:   filepath.Join(root, "cef.log"),
		Log: slog.New(slog.NewTextHandler(os.Stderr,
			&slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatalf("start CEF host: %v", err)
	}
	defer func() {
		shutdown, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		if err := host.Shutdown(shutdown); err != nil {
			t.Errorf("shutdown CEF host: %v", err)
		}
	}()
	shell, err := host.CreateShellWindow("about:blank", Rect{X: 40, Y: 40, W: 900, H: 700}, false)
	if err != nil {
		t.Fatalf("create window: %v", err)
	}
	var handle Handle
	if mode == "page" {
		// Match cmd/gormlin startup. The first content browser already exists
		// while the app's shell document is still at about:blank.
		handle, err = host.CreateBrowser("about:blank", Rect{W: 800, H: 600})
		if err != nil {
			t.Fatalf("create blank initial content browser: %v", err)
		}
		if err := host.Navigate(shell, ShellURL); err != nil {
			t.Fatalf("navigate to shell resources: %v", err)
		}
		if err := host.Navigate(handle, server.URL+"/"); err != nil {
			t.Fatalf("navigate initial content browser: %v", err)
		}
	} else {
		handle, err = host.CreateBrowser(server.URL+"/", Rect{W: 800, H: 600})
		if err != nil {
			t.Fatalf("create content browser: %v", err)
		}
	}
	if err := host.Show(handle, true); err != nil {
		t.Fatalf("show content browser: %v", err)
	}

	type jsObservation struct {
		UA             string          `json:"ua"`
		Brands         json.RawMessage `json:"brands"`
		Marker         string          `json:"marker"`
		ImportedUA     string          `json:"importedUA"`
		ImportedBrands json.RawMessage `json:"importedBrands"`
		Entropy        struct {
			FullVersionList []brandVersion `json:"fullVersionList"`
			Architecture    string
			PlatformVersion string
		}
	}
	js := map[string]jsObservation{}
	requests := map[string]http.Header{}
	for len(js) < 11 || len(requests) < 12 {
		select {
		case <-ctx.Done():
			t.Fatalf("incomplete probe: page/worker observations=%d requests=%d", len(js), len(requests))
		case incoming := <-headers:
			t.Logf("%s UA=%q CH=%q CH-full=%q", incoming.path, incoming.data.Get("User-Agent"),
				incoming.data.Get("Sec-CH-UA"), incoming.data.Get("Sec-CH-UA-Full-Version-List"))
			requests[incoming.path] = incoming.data
		case ev := <-host.Events():
			if ev.Kind != EventConsole || ev.Handle != handle || !strings.HasPrefix(ev.Console.Message, "BRAND ") {
				continue
			}
			source, raw, _ := strings.Cut(strings.TrimPrefix(ev.Console.Message, "BRAND "), " ")
			t.Logf("%s %s", source, raw)
			if source == "error" {
				t.Fatalf("probe page error: %s", raw)
			}
			if strings.HasSuffix(source, "-error") {
				t.Fatalf("%s worker error: %s", source, raw)
			}
			var value jsObservation
			if err := json.Unmarshal([]byte(raw), &value); err != nil {
				t.Fatalf("decode %s: %v", source, err)
			}
			js[source] = value
		}
	}
	suffix := " Gormlin/" + brandingBuildVersion
	if mode == "stock" {
		if strings.Contains(js["page"].UA, " Gormlin/") ||
			len(js["page"].Entropy.FullVersionList) == 0 ||
			requests["/headers"].Get("Sec-CH-UA-Full-Version-List") == "" {
			t.Errorf("stock page branded: %q", js["page"].UA)
		}
		return
	}
	if !strings.HasSuffix(js["page"].UA, suffix) || !strings.HasSuffix(requests["/"].Get("User-Agent"), suffix) {
		t.Errorf("missing trailing %q from page or first request", suffix)
	}
	if mode == "full" {
		if !strings.Contains(requests["/"].Get("Sec-CH-UA"), "Chromium") ||
			requests["/headers"].Get("Sec-CH-UA-Full-Version-List") != "" ||
			len(js["page"].Entropy.FullVersionList) != 0 ||
			js["page"].Entropy.Architecture != "" || js["page"].Entropy.PlatformVersion != "" {
			t.Error("full settings override did not retain low-entropy hints and strip high-entropy hints as observed")
		}
		return
	}
	const branded = "Gormlin Chromium"
	if !strings.Contains(requests["/"].Get("Sec-CH-UA"), branded) ||
		!strings.Contains(requests["/headers"].Get("Sec-CH-UA-Full-Version-List"), branded) ||
		!strings.Contains(string(js["page"].Brands), branded) ||
		len(js["page"].Entropy.FullVersionList) < 3 || js["page"].Entropy.Architecture == "" ||
		js["page"].Entropy.PlatformVersion == "" {
		t.Error("page override missing Gormlin brand or native high-entropy client hints")
	}
	if !strings.Contains(string(js["frame"].Brands), branded) ||
		!strings.HasSuffix(js["frame"].UA, suffix) {
		t.Error("iframe did not inherit the page override")
	}
	if !strings.Contains(string(js["cross-frame"].Brands), branded) ||
		!strings.HasSuffix(js["cross-frame"].UA, suffix) ||
		!strings.Contains(requests["/cross-frame"].Get("Sec-CH-UA"), branded) ||
		!strings.Contains(requests["/cross-headers"].Get("Sec-CH-UA"), branded) {
		t.Error("cross-origin iframe did not inherit the page override")
	}
	if !strings.Contains(string(js["dedicated"].Brands), branded) ||
		!strings.HasSuffix(js["dedicated"].UA, suffix) ||
		js["dedicated"].Marker != "worker-end" ||
		!strings.HasSuffix(js["dedicated"].ImportedUA, suffix) ||
		!strings.Contains(string(js["dedicated"].ImportedBrands), branded) {
		t.Error("dedicated worker did not inherit the page override")
	}
	for _, name := range []string{"module", "chunked", "integrity", "blob", "data"} {
		if !strings.Contains(string(js[name].Brands), branded) ||
			!strings.HasSuffix(js[name].UA, suffix) || js[name].Marker == "" {
			t.Errorf("%s worker did not inherit page branding through the end of its body", name)
		}
	}
	if strings.Contains(string(js["shared"].Brands), branded) ||
		strings.HasSuffix(js["shared"].UA, suffix) {
		t.Error("shared worker branding changed from the stock baseline")
	}
	if strings.Contains(string(js["service"].Brands), branded) ||
		strings.HasSuffix(js["service"].UA, suffix) ||
		len(js["service"].Entropy.FullVersionList) == 0 {
		t.Error("service worker did not retain stock Chromium metadata")
	}
}
