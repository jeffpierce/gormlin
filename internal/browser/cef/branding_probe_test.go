//go:build ceftrustedinput && (windows || linux)

package cef

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// brandingProbeRead runs in every JavaScript realm the probe opens. Bot
// checks read these exact facts: a getter that stringifies without its
// WebIDL name, or a stack frame from a script the page did not load, marks
// the identity API as replaced (gormlin_bugs:733, Turnstile 600010).
const brandingProbeRead = `
function readBranding() {
  const nav = Object.getPrototypeOf(navigator);
  const getter = Object.getOwnPropertyDescriptor(nav, 'userAgent').get;
  let stack = '';
  try { getter.call({}); } catch (e) { stack = String(e.stack); }
  return {ua: navigator.userAgent,
    brands: (navigator.userAgentData?.brands || []).map(b => b.brand),
    getter: Function.prototype.toString.call(getter), stack};
}`

const brandingProbeWorker = brandingProbeRead + `
if (typeof SharedWorkerGlobalScope !== 'undefined' && self instanceof SharedWorkerGlobalScope)
  onconnect = e => e.ports[0].postMessage(readBranding());
else if (typeof ServiceWorkerGlobalScope !== 'undefined' && self instanceof ServiceWorkerGlobalScope)
  addEventListener('message', e => e.ports[0].postMessage(readBranding()));
else postMessage(readBranding());`

const brandingProbePage = `<!doctype html><meta charset=utf-8><body><script>` + brandingProbeRead + `
const log = (name, value) => console.log('BRAND ' + name + ' ' + JSON.stringify(value));
const workerSource = ` + "`" + `__WORKER__` + "`" + `;
(async () => {
  log('page', readBranding());
  addEventListener('message', e => { if (e.data?.brand) log('cross-frame', e.data.brand); });
  const frame = document.createElement('iframe');
  frame.src = '__CROSS__';
  document.body.append(frame);
  await fetch('/headers');
  const dedicated = new Worker('/worker.js');
  dedicated.onmessage = e => log('dedicated', e.data);
  const blob = new Worker(URL.createObjectURL(new Blob([workerSource], {type: 'text/javascript'})));
  blob.onmessage = e => log('blob', e.data);
  const shared = new SharedWorker('/worker.js');
  shared.port.onmessage = e => log('shared', e.data);
  shared.port.start();
  await navigator.serviceWorker.register('/worker.js');
  const registration = await navigator.serviceWorker.ready;
  const channel = new MessageChannel();
  channel.port1.onmessage = e => log('service', e.data);
  registration.active.postMessage(null, [channel.port2]);
})().catch(e => log('error', String(e)));
</script>`

type brandingObservation struct {
	UA     string   `json:"ua"`
	Brands []string `json:"brands"`
	Getter string   `json:"getter"`
	Stack  string   `json:"stack"`
}

// TestHostBrowserBranding needs a real CEF runtime. Run this test alone,
// since the other gated tests also own the process's one CEF lifetime.
func TestHostBrowserBranding(t *testing.T) {
	root := os.Getenv("GORMLIN_CEF_BRANDING_ROOT")
	if root == "" {
		// Chromium on Windows keeps BrowserMetrics open until process exit,
		// so the parent owns cleanup after the witness process exits.
		run := exec.Command(os.Args[0], "-test.run=^TestHostBrowserBranding$", "-test.v")
		run.Env = append(os.Environ(), "GORMLIN_CEF_BRANDING_ROOT="+t.TempDir())
		out, err := run.CombinedOutput()
		t.Logf("%s", out)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	type request struct {
		path string
		ua   string
		ch   string
	}
	requests := make(chan request, 32)
	record := func(r *http.Request) {
		requests <- request{r.URL.Path, r.Header.Get("User-Agent"), r.Header.Get("Sec-CH-UA")}
	}
	cross := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(r)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html><script>"+brandingProbeRead+
			"parent.postMessage({brand: readBranding()}, '*');</script>")
	}))
	defer cross.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(r)
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			page := strings.Replace(brandingProbePage, "__CROSS__",
				strings.Replace(cross.URL, "127.0.0.1", "localhost", 1)+"/frame", 1)
			fmt.Fprint(w, strings.Replace(page, "__WORKER__", brandingProbeWorker, 1))
		case "/worker.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, brandingProbeWorker)
		case "/headers":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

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
		Log:       slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})),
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
	if _, err := host.CreateShellWindow("about:blank", Rect{X: 40, Y: 40, W: 900, H: 700}, false); err != nil {
		t.Fatalf("create window: %v", err)
	}
	handle, err := host.CreateBrowser(server.URL+"/", Rect{W: 800, H: 600})
	if err != nil {
		t.Fatalf("create content browser: %v", err)
	}
	if err := host.Show(handle, true); err != nil {
		t.Fatalf("show content browser: %v", err)
	}

	realms := []string{"page", "cross-frame", "dedicated", "blob", "shared", "service"}
	js := map[string]brandingObservation{}
	headers := map[string]request{}
	for len(js) < len(realms) || headers["/"].ua == "" || headers["/frame"].ua == "" || headers["/worker.js"].ua == "" {
		select {
		case <-ctx.Done():
			t.Fatalf("incomplete probe: realms=%v requests=%v", js, headers)
		case r := <-requests:
			headers[r.path] = r
		case ev := <-host.Events():
			if ev.Kind != EventConsole || ev.Handle != handle || !strings.HasPrefix(ev.Console.Message, "BRAND ") {
				continue
			}
			name, raw, _ := strings.Cut(strings.TrimPrefix(ev.Console.Message, "BRAND "), " ")
			if name == "error" {
				t.Fatalf("probe page error: %s", raw)
			}
			var value brandingObservation
			if err := json.Unmarshal([]byte(raw), &value); err != nil {
				t.Fatalf("decode %s: %v", name, err)
			}
			js[name] = value
		}
	}

	// One identity, set once in CEF settings, is what every request and every
	// realm reports: the Gormlin product token, with Chromium's own brands.
	want := headers["/"].ua
	if !strings.Contains(want, " Gormlin/"+brandingBuildVersion+" ") {
		t.Errorf("document request User-Agent %q lacks the Gormlin product token", want)
	}
	for path, r := range headers {
		if r.ua != want || strings.Contains(r.ch, "Gormlin") {
			t.Errorf("request %s: User-Agent %q Sec-CH-UA %q; want User-Agent %q and stock brands", path, r.ua, r.ch, want)
		}
	}
	for _, name := range realms {
		got := js[name]
		if got.UA != want {
			t.Errorf("%s navigator.userAgent %q; want %q", name, got.UA, want)
		}
		for _, brand := range got.Brands {
			if strings.Contains(brand, "Gormlin") {
				t.Errorf("%s brands %v; want Chromium's own list", name, got.Brands)
			}
		}
		if !strings.Contains(got.Getter, "get userAgent()") || strings.Contains(got.Stack, "gormlin://") {
			t.Errorf("%s userAgent getter is replaced: toString %q stack %q", name, got.Getter, got.Stack)
		}
	}
}
