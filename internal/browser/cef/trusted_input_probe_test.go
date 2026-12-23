//go:build ceftrustedinput && (windows || linux)

package cef

// Trust gate as an automated check: host-injected click and key events
// (the same ClickContext / KeySequenceContext / TextKeyContext the browser
// tool family drives) must reach a real document as isTrusted === true.
//
// Needs a real CEF runtime and a display; it opens a visible CEF Views window.
// Run it with tools/cef/README.md's command. The runtime directory comes from
// GORMLIN_CEF_RELEASE_DIR (see trusted_input_main_*_test.go).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

const trustedInputProbeRootEnv = "GORMLIN_CEF_TRUSTED_INPUT_PROBE_ROOT"

const trustedInputPage = `<!doctype html><meta charset=utf-8><title>probe</title>
<style>:root { color-scheme: dark; background: #202124; } body { min-height: 200vh; }</style>
<input id=i style="position:fixed;left:0;top:0;width:300px;height:300px">
<button disabled style="position:fixed;left:340px;top:0;width:100px;height:100px">Disabled</button>
<textarea id=ta style="position:fixed;left:0;top:320px;width:300px;height:100px"></textarea>
<form onsubmit="event.preventDefault(); window.probeSubmits++" style="position:fixed;left:340px;top:320px;margin:0">
<label id=lb style="display:block;height:60px">Name <input id=one style="width:200px;height:40px"></label></form>
<div id=ed contenteditable style="position:fixed;left:340px;top:420px;width:300px;height:60px;white-space:pre-wrap"></div>
<div id=sh style="position:fixed;left:340px;top:500px;width:200px;height:40px"></div>
<script>
sh.attachShadow({mode: 'open'}).innerHTML = '<input style="width:190px;height:30px">';
window.probeSubmits = 0;
window.probeInputCount = 0;
window.probeKeys = [];
for (const type of ['mousemove','wheel','click','keydown','input']) {
  document.addEventListener(type, () => window.probeInputCount++, true);
}
for (const type of ['mousedown','mouseup','click','keydown','keypress','keyup','input']) {
  document.addEventListener(type, e => console.log('PROBE ' + JSON.stringify({type: e.type, trusted: e.isTrusted, key: e.key || '', char_code: e.charCode || 0, client_x: e.clientX || 0, client_y: e.clientY || 0, data: e.data || '', value: e.target.value || ''})), true);
}
for (const type of ['keydown','keypress','keyup','input']) {
  document.addEventListener(type, e => window.probeKeys.push({type, trusted: e.isTrusted, key: e.key || '', code: e.code || ''}), true);
}
</script>`

// verifyProbeText types a mixed text where the platform's file sets it.
var verifyProbeText = func(*testing.T, context.Context, *Host, Handle) {}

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

	root := os.Getenv(trustedInputProbeRootEnv)
	if runtime.GOOS == "linux" {
		root = t.TempDir()
	} else if root == "" {
		t.Fatal("trusted input requires the Windows probe supervisor")
	}
	for _, dir := range []string{"artifacts", "objects"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := ConfigureShellResources("gormlin-artifacts", filepath.Join(root, "artifacts"), filepath.Join(root, "objects")); err != nil {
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
	shell, err := host.CreateShellWindow("about:blank", Rect{X: 40, Y: 40, W: 900, H: 700}, false)
	if err != nil {
		t.Fatalf("create window: %v", err)
	}
	handle := showInputProbe(t, host, server.URL+"/")
	if os.Getenv("GORMLIN_CEF_PROBE_ZOOM") != "" {
		verifyZoomedInput(t, ctx, host, handle)
		return
	}
	if os.Getenv("GORMLIN_CEF_PROBE_QUEUE_TIMEOUT") != "" {
		verifyProbeQueueTimeouts(t, ctx, host, shell, handle, server.URL)
		return
	}
	err = verifyTrustedProbeInput(t, ctx, host, handle, "trusted-input-probe")
	logInputProbeScale(t, ctx, host, handle)
	verifyProbeText(t, ctx, host, handle)
	if os.Getenv("GORMLIN_CEF_PROBE_SEND_TIMEOUT") != "" {
		verifyProbeSendTimeouts(t, ctx, host, handle)
	}
	if err != nil {
		// The immediate input is permitted to fail with its typed cause. A
		// separate, staged sibling still has to prove trusted delivery.
		var delivery *inputDeliveryError
		if !errors.As(err, &delivery) {
			t.Fatalf("immediate input failed without a delivery outcome: %v", err)
		}
		t.Logf("immediate input outcome: %v", delivery)
	}
	if os.Getenv("GORMLIN_CEF_PROBE_INDUCE") != "" {
		verifyProbeInputFailures(t, ctx, host, handle)
	} else if err == nil {
		return
	}

	if err := host.Show(handle, false); err != nil {
		t.Fatal(err)
	}
	sibling := showInputProbe(t, host, server.URL+"/sibling")
	// This separate witness gives a newly shown widget time to render. The
	// initial action is never repeated and still has its own outcome above.
	time.Sleep(250 * time.Millisecond)
	if err := verifyTrustedProbeInput(t, ctx, host, sibling, "trusted-input-sibling"); err != nil {
		t.Fatalf("sibling %d failed after input refusal on handle %d: %v", sibling, handle, err)
	}
	t.Logf("trusted input delivered to sibling handle=%d after handle=%d input failed", sibling, handle)
}

func showInputProbe(t *testing.T, host *Host, url string) Handle {
	t.Helper()
	handle, err := host.CreateBrowser(url, Rect{W: 800, H: 600})
	if err != nil {
		t.Fatalf("create content browser: %v", err)
	}
	if err := host.Show(handle, true); err != nil {
		t.Fatalf("show content browser: %v", err)
	}
	waitLoadEnd(t, host, handle)
	return handle
}

func verifyTrustedProbeInput(t *testing.T, ctx context.Context, host *Host, handle Handle, id string) error {
	t.Helper()
	inputCtx := diag.WithDispatch(ctx, diag.Dispatch{ID: id, Action: "trusted_input_probe"})
	if err := host.ClickContext(inputCtx, handle, 100, 100, 0, 1, 0); err != nil {
		return fmt.Errorf("host click: %w", err)
	}
	clicks := waitProbe(t, host, handle, "mousedown", "mouseup", "click")
	want, err := probeKeyExpectationFor(runtime.GOOS)
	if err != nil {
		t.Fatal(err)
	}
	if err := injectProbeKey(inputCtx, host, handle); err != nil {
		return fmt.Errorf("host key: %w", err)
	}
	keys := waitProbe(t, host, handle, want.eventTypes...)

	for name, ev := range clicks {
		if !ev.Trusted {
			t.Errorf("%s arrived with isTrusted=false", name)
		}
	}
	for _, problem := range want.problems(keys) {
		t.Error(problem)
	}
	t.Logf("dispatch_id=%s observed clicks: %v; keys: %v", id, clicks, keys)
	return nil
}
