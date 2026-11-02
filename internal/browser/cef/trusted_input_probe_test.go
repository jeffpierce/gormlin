//go:build ceftrustedinput && (windows || linux)

package cef

// ADR-0004 A4-01 as an automated check: host-injected click and key events
// (the same ClickContext / KeySequenceContext / TextKeyContext the browser
// tool family drives) must reach a real document as isTrusted === true.
//
// Needs a real CEF runtime and a display; it opens a visible CEF Views window.
// Run it with tools/cef/README.md's command. The runtime directory comes from
// GORMLIN_CEF_RELEASE_DIR (see trusted_input_main_*_test.go).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const trustedInputPage = `<!doctype html><meta charset=utf-8><title>probe</title>
<input id=i style="position:fixed;left:0;top:0;width:300px;height:300px">
<script>
for (const type of ['mousedown','mouseup','click','keydown','keypress','keyup']) {
  document.addEventListener(type, e => console.log('PROBE ' + JSON.stringify({type: e.type, trusted: e.isTrusted, key: e.key || ''})), true);
}
</script>`

type probeEvent struct {
	Type    string `json:"type"`
	Trusted bool   `json:"trusted"`
	Key     string `json:"key"`
}

// waitProbe collects PROBE console lines for handle until every wanted event
// type has arrived, and fails naming the types that did not.
func waitProbe(t *testing.T, h *Host, handle Handle, want ...string) map[string]probeEvent {
	t.Helper()
	got := map[string]probeEvent{}
	deadline := time.After(15 * time.Second)
	for {
		missing := []string{}
		for _, w := range want {
			if _, ok := got[w]; !ok {
				missing = append(missing, w)
			}
		}
		if len(missing) == 0 {
			return got
		}
		select {
		case ev := <-h.Events():
			if ev.Kind != EventConsole || ev.Handle != handle || !strings.HasPrefix(ev.Console.Message, "PROBE ") {
				continue
			}
			var pe probeEvent
			if err := json.Unmarshal([]byte(strings.TrimPrefix(ev.Console.Message, "PROBE ")), &pe); err != nil {
				t.Fatalf("probe line %q is not JSON: %v", ev.Console.Message, err)
			}
			got[pe.Type] = pe
		case <-deadline:
			t.Fatalf("page never reported %v (got %v)", missing, got)
		}
	}
}

func waitLoadEnd(t *testing.T, h *Host, handle Handle) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case ev := <-h.Events():
			if ev.Kind == EventLoadError && ev.Handle == handle {
				t.Fatalf("probe page failed to load: code=%d url=%s", ev.LoadError.Code, ev.LoadError.URL)
			}
			if ev.Kind == EventLoadEnd && ev.Handle == handle {
				return
			}
		case <-deadline:
			t.Fatal("probe page did not finish loading")
		}
	}
}

func TestHostInjectedInputIsTrusted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, trustedInputPage)
	}))
	defer server.Close()

	root := t.TempDir()
	for _, dir := range []string{"artifacts", "objects"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := ConfigureShellResources("gormlin-probe.invalid", filepath.Join(root, "artifacts"), filepath.Join(root, "objects")); err != nil {
		t.Fatalf("configure shell resources: %v", err)
	}
	ctx := context.Background()
	host, err := Start(ctx, Options{
		Title:     "Gormlin trusted-input probe",
		CachePath: filepath.Join(root, "cef-content"),
		LogPath:   filepath.Join(root, "cef.log"),
		Log:       nil,
	})
	if err != nil {
		t.Fatalf("start CEF host: %v", err)
	}
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := host.Shutdown(shutdown); err != nil {
			t.Errorf("shutdown CEF host: %v", err)
		}
	}()
	if _, err := host.CreateShellWindow("about:blank", Rect{X: 40, Y: 40, W: 900, H: 700}); err != nil {
		t.Fatalf("create window: %v", err)
	}
	handle, err := host.CreateBrowser(server.URL+"/", Rect{W: 800, H: 600})
	if err != nil {
		t.Fatalf("create content browser: %v", err)
	}
	if err := host.Show(handle, true); err != nil {
		t.Fatalf("show content browser: %v", err)
	}
	waitLoadEnd(t, host, handle)

	if err := host.ClickContext(ctx, handle, 100, 100, 0, 1, 0); err != nil {
		t.Fatalf("host click: %v", err)
	}
	clicks := waitProbe(t, host, handle, "mousedown", "mouseup", "click")
	if err := injectProbeKey(ctx, host, handle); err != nil {
		t.Fatalf("host key: %v", err)
	}
	keys := waitProbe(t, host, handle, "keydown", "keypress", "keyup")

	for _, group := range []map[string]probeEvent{clicks, keys} {
		for name, ev := range group {
			if !ev.Trusted {
				t.Errorf("%s arrived with isTrusted=false", name)
			}
		}
	}
	if keys["keydown"].Key != "a" {
		t.Errorf("keydown key = %q, want %q", keys["keydown"].Key, "a")
	}
	t.Logf("trusted: %v %v", clicks, keys)
}
