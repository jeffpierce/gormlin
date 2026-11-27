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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/extensions"
)

type extensionWitnessReceipt struct {
	Message            string `json:"msg"`
	SourceID           int    `json:"source_browser_id"`
	Host               string `json:"url_host"`
	TabID              string `json:"new_tab_id"`
	Cause              string `json:"cause"`
	Effect             string `json:"effect"`
	HideMS             int    `json:"creation_to_hide_ms"`
	ShownMS            int64  `json:"creation_to_tab_shown_ms"`
	Profile            string `json:"profile"`
	SettleMS           int64  `json:"settle_ms"`
	SettleOutcome      string `json:"settle_outcome"`
	VisibilitySample   string `json:"native_visibility_sample"`
	VisibilityObserved bool   `json:"native_visibility_observed"`
	WindowCount        int    `json:"window_count"`
	VisibleMS          int    `json:"visible_ms"`
	FirstShowTickMS    uint64 `json:"first_show_tick_ms"`
	BlockedShowCount   int    `json:"blocked_show_count"`
}

type extensionWitnessTab struct {
	address, id string
	handle      Handle
	private     bool
}

type extensionWitnessReceipts chan extensionWitnessReceipt

func (out extensionWitnessReceipts) Write(p []byte) (int, error) {
	var row extensionWitnessReceipt
	if err := json.Unmarshal(p, &row); err != nil {
		return 0, err
	}
	switch row.Message {
	case "browser extension window adopted", "browser extension window fallback",
		"browser extension private window hidden", "browser extension window visibility closed":
		out <- row
	}
	return len(p), nil
}

// Run this test alone on the staged CEF runtime. Each gated test owns one
// process-wide CEF lifetime. The callback presents a real owned page browser.
func TestHostAdoptsExtensionWindows(t *testing.T) {
	// Chromium can hold its BrowserMetrics file open until process exit.
	// The outer test owns and cleans the profile after this process returns.
	const profileEnv = "GORMLIN_CEF_EXTENSION_WITNESS_PROFILE"
	root := os.Getenv(profileEnv)
	if root == "" {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(executable, "-test.run=^TestHostAdoptsExtensionWindows$", "-test.v", "-test.timeout=105s")
		cmd.Env = append(os.Environ(), profileEnv+"="+t.TempDir())
		output, err := cmd.CombinedOutput()
		t.Logf("%s", output)
		if err != nil {
			t.Fatal(err)
		}
		return
	}

	slowStarted, releaseSlow := make(chan struct{}), make(chan struct{})
	var startOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseSlow) }) }
	requests := make(chan string, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/sibling":
			fmt.Fprint(w, "<!doctype html><title>Extension witness sibling</title>")
		case "/slow":
			startOnce.Do(func() { close(slowStarted) })
			select {
			case <-releaseSlow:
				fmt.Fprint(w, "sibling request completed")
			case <-r.Context().Done():
			}
		case "/extension":
			select {
			case requests <- r.URL.RawQuery:
			default:
			}
			fmt.Fprint(w, "<!doctype html><title>Extension witness target</title><main>Extension witness target</main>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	defer release()

	for _, dir := range []string{"artifacts", "objects"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := ConfigureShellResources("gormlin-artifacts", filepath.Join(root, "artifacts"), filepath.Join(root, "objects")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 85*time.Second)
	defer cancel()
	receipts := make(extensionWitnessReceipts, 16)
	host, err := Start(ctx, Options{
		Title: "Gormlin extension-window witness", CachePath: filepath.Join(root, "cef-content"),
		LogPath: filepath.Join(root, "cef.log"), Log: slog.New(slog.NewJSONHandler(receipts, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		release()
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := host.Shutdown(shutdown); err != nil {
			t.Errorf("shutdown extension witness: %v", err)
		}
	}()
	rect := Rect{X: 40, Y: 40, W: 900, H: 700}
	if _, err := host.CreateShellWindow("about:blank", rect, false); err != nil {
		t.Fatal(err)
	}
	opened := make(chan extensionWitnessTab, 8)
	var failPrivateBlank atomic.Bool
	host.SetExtensionWindowOpen(func(ctx context.Context, address string, private bool) (ExtensionWindowReplacement, error) {
		if strings.HasSuffix(address, "?api=fallback") || (private && address == "" && failPrivateBlank.Load()) {
			return ExtensionWindowReplacement{}, ErrExtensionShellUnavailable
		}
		destination := address
		if address == "" {
			destination = "gormlin://home/"
			if private {
				destination = "gormlin://home/private/"
			}
		}
		create := host.CreateBrowser
		if private {
			create = host.CreatePrivateBrowser
		}
		handle, err := create(destination, Rect{W: 800, H: 600})
		if err != nil {
			return ExtensionWindowReplacement{}, err
		}
		replacement := ExtensionWindowReplacement{TabID: fmt.Sprintf("cef-%d", handle)}
		key, ok := host.BrowserKey(handle)
		if !ok {
			return replacement, fmt.Errorf("owned browser key unavailable for %d", handle)
		}
		replacement.Rollback = func(ctx context.Context, _ error) error {
			_, err := host.CloseBrowser(ctx, key, CloseVisible).Wait(ctx)
			return err
		}
		if _, err := host.ShowBrowser(ctx, key, true).Wait(ctx); err != nil {
			return replacement, err
		}
		if err := extensionWitnessCommit(ctx, host, handle, destination); err != nil {
			return replacement, err
		}
		opened <- extensionWitnessTab{address, replacement.TabID, handle, private}
		return replacement, nil
	})

	fixture := filepath.Join("tools", "witness", "extension-create")
	if _, err := os.Stat(filepath.Join(fixture, "manifest.json")); os.IsNotExist(err) {
		fixture = filepath.Join("..", "..", "..", fixture)
	}
	fixture, err = filepath.Abs(fixture)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := extensions.New(ctx, extensions.Config{
		Control: host, DataRoot: root, Log: host.log,
		OpenTab: func(ctx context.Context, url string) error {
			_, err := host.CreateBrowser(url, Rect{W: 800, H: 600})
			return err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	installed, err := authority.InstallExtensionFolder(ctx, fixture)
	if err != nil {
		t.Fatalf("install unpacked witness through Chromium: %v", err)
	}
	t.Logf("installed unpacked witness id=%s", installed.ID)
	controls, err := host.CreateBrowser("chrome-extension://"+installed.ID+"/witness.html", Rect{W: 800, H: 600})
	if err != nil {
		t.Fatal(err)
	}
	waitLoadEnd(t, host, controls)
	if err := host.EvalContext(ctx, controls, `console.log('extension page branding ' + JSON.stringify({
		ua: navigator.userAgent, brands: navigator.userAgentData?.brands
	}))`); err != nil {
		t.Fatal(err)
	}
	t.Log(waitExtensionWitnessConsole(t, host, controls, "extension page branding "))
	sibling, err := host.CreateBrowser(server.URL+"/sibling", Rect{W: 800, H: 600})
	if err != nil {
		t.Fatal(err)
	}
	waitLoadEnd(t, host, sibling)
	eval := func(t *testing.T, handle Handle, script string) {
		t.Helper()
		if err := host.EvalContext(ctx, handle, script); err != nil {
			t.Fatal(err)
		}
	}
	eval(t, sibling, `fetch('/slow').then(response => response.text()).then(console.log)`)
	select {
	case <-slowStarted:
	case <-ctx.Done():
		t.Fatal("sibling did not issue the slow request")
	}

	witnessExtensionAdoption(t, ctx, host, controls, sibling, server.URL, requests, receipts, opened, &failPrivateBlank)
	eval(t, sibling, `console.log('sibling responsive while request pending')`)
	waitExtensionWitnessConsole(t, host, sibling, "sibling responsive while request pending")
	release()
	waitExtensionWitnessConsole(t, host, sibling, "sibling request completed")
	t.Log("sibling renderer responded while its request was pending and read the response after the extension calls")
}

func waitExtensionWitnessConsole(t *testing.T, host *Host, handle Handle, prefix string) string {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case ev := <-host.Events():
			if ev.Kind == EventConsole && ev.Handle == handle && strings.HasPrefix(ev.Console.Message, prefix) {
				return ev.Console.Message
			}
		case <-deadline.C:
			t.Fatalf("browser %d did not report %q", handle, prefix)
			return ""
		}
	}
}
