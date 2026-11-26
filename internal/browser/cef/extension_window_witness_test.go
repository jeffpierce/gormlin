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
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/extensions"
)

type extensionWitnessReceipt struct {
	Message  string `json:"msg"`
	SourceID int    `json:"source_browser_id"`
	Host     string `json:"url_host"`
	TabID    string `json:"new_tab_id"`
	Cause    string `json:"cause"`
	Effect   string `json:"effect"`
	HideMS   int    `json:"creation_to_hide_ms"`
	ShownMS  int64  `json:"creation_to_tab_shown_ms"`
}

type extensionWitnessReceipts chan extensionWitnessReceipt

func (out extensionWitnessReceipts) Write(p []byte) (int, error) {
	var row extensionWitnessReceipt
	if err := json.Unmarshal(p, &row); err != nil {
		return 0, err
	}
	switch row.Message {
	case "browser extension window adopted", "browser extension window fallback":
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
			fmt.Fprint(w, "<!doctype html><title>Extension witness target</title>")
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
	type openedTab struct {
		address, id string
		handle      Handle
	}
	opened := make(chan openedTab, 8)
	host.SetExtensionWindowOpen(func(ctx context.Context, address string) (string, error) {
		if strings.HasSuffix(address, "?api=fallback") {
			return "", ErrExtensionShellUnavailable
		}
		destination := address
		if address == "" {
			destination = server.URL + "/extension?api=blank"
		}
		handle, err := host.CreateBrowser(destination, Rect{W: 800, H: 600})
		if err != nil {
			return "", err
		}
		key, ok := host.BrowserKey(handle)
		if !ok {
			return "", fmt.Errorf("owned browser key unavailable for %d", handle)
		}
		if _, err := host.ShowBrowser(ctx, key, true).Wait(ctx); err != nil {
			return "", err
		}
		id := fmt.Sprintf("cef-%d", handle)
		opened <- openedTab{address, id, handle}
		return id, nil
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

	for _, name := range []string{"tabs", "windows", "blank", "fallback", "incognito"} {
		t.Run(name, func(t *testing.T) {
			query := "api=" + name
			target, api, wantCause, wantEffect := server.URL+"/extension?"+query, name, "", ""
			switch name {
			case "blank":
				api, target = "tabs", ""
			case "fallback":
				api, wantCause, wantEffect = "windows", "shell_unavailable", "native_window_visible"
			case "incognito":
				api, wantCause, wantEffect = "windows", "profile_mismatch", "native_window_untouched"
			}
			request := map[string]any{"action": "create", "api": api, "incognito": name == "incognito"}
			if target != "" {
				request["url"] = target
			}
			payload, _ := json.Marshal(request)
			eval(t, controls, fmt.Sprintf(`chrome.runtime.sendMessage(%s).then(
				value => console.log('extension API ' + JSON.stringify(value)),
				error => console.log('extension API rejected ' + String(error)))`, payload))
			deadline := time.NewTimer(16 * time.Second)
			defer deadline.Stop()
			var tab openedTab
			var receipt extensionWitnessReceipt
			loaded := map[Handle]bool{}
			hits := 0
			for receipt.Message == "" || (wantCause == "" && (tab.handle == 0 || !loaded[tab.handle])) || (wantCause != "" && hits == 0) {
				select {
				case seen := <-opened:
					if seen.address == target {
						tab = seen
					}
				case rawQuery := <-requests:
					if rawQuery == query {
						hits++
					}
				case row := <-receipts:
					t.Logf("extension window receipt %+v", row)
					if row.Message == "browser extension window fallback" && wantCause == "" {
						t.Fatalf("chrome.%s.create fell back after %d target requests: %s (%s)", api, hits, row.Cause, row.Effect)
					}
					receipt = row
				case ev := <-host.Events():
					if ev.Kind == EventLoadEnd && ev.LoadEnd.Status == http.StatusOK {
						loaded[ev.Handle] = true
					}
					if ev.Kind == EventConsole && ev.Handle == controls && strings.HasPrefix(ev.Console.Message, "extension API ") {
						t.Log(ev.Console.Message)
					}
				case <-deadline.C:
					t.Fatalf("chrome.%s.create: %d target requests, tab=%+v, load=%t, receipt=%+v", api, hits, tab, loaded[tab.handle], receipt)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			if wantCause != "" {
				if receipt.Cause != wantCause || receipt.Effect != wantEffect || receipt.TabID != "" {
					t.Fatalf("fallback did not preserve the source browser window: %+v", receipt)
				}
			} else if receipt.TabID != tab.id || receipt.SourceID == 0 ||
				(target != "" && receipt.Host != "127.0.0.1") || receipt.Effect != "gormlin_tab_shown_native_browser_closed" {
				t.Fatalf("adoption did not confirm the expected tab and native closure: %+v", receipt)
			}
		})
	}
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
