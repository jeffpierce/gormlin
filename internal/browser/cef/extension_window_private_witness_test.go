//go:build ceftrustedinput && (windows || linux)

package cef

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The replacement has a live document at the requested address before the
// callback grants the native source permission to close.
func extensionWitnessCommit(ctx context.Context, host *Host, handle Handle, address string) error {
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		result, err := host.ReadContextEval(ctx, handle, nil,
			`document.readyState === 'loading' ? '' : location.href`)
		if err == nil && result.Value == address {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("replacement did not commit %s: last URL=%q read error=%v: %w", address, result.Value, err, ctx.Err())
		case <-tick.C:
		}
	}
}

func witnessExtensionAdoption(t *testing.T, ctx context.Context, host *Host, controls, sibling Handle, baseURL string,
	requests <-chan string, receipts <-chan extensionWitnessReceipt, opened <-chan extensionWitnessTab, failPrivateBlank *atomic.Bool) {
	t.Helper()
	call := func(t *testing.T, name, api string, private, blank, update bool) extensionWitnessTab {
		t.Helper()
		query := "api=" + name
		target := baseURL + "/extension?" + query
		request := map[string]any{"action": "create", "api": api, "incognito": private}
		switch {
		case update:
			request["updateUrl"] = target
			request["updateDelayMs"] = 250
		case blank:
			target = ""
		default:
			request["url"] = target
		}
		payload, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		if err := host.EvalContext(ctx, controls, fmt.Sprintf(`chrome.runtime.sendMessage(%s).then(
			value => console.log('extension API ' + JSON.stringify(value)),
			error => console.log('extension API rejected ' + String(error)))`, payload)); err != nil {
			t.Fatal(err)
		}
		deadline := time.NewTimer(16 * time.Second)
		defer deadline.Stop()
		var tab extensionWitnessTab
		var receipt, finalVisibility extensionWitnessReceipt
		fallback := name == "fallback" || name == "incognito-blank-fallback"
		var settleCheck <-chan time.Time
		var hiddenSourceID int
		var checkedWhileSettling bool
		hits := 0
		wantFinalVisibility := runtime.GOOS == "windows" && (!fallback || private)
		for receipt.Message == "" || (!fallback && tab.handle == 0) || (fallback && !blank && hits == 0) ||
			(wantFinalVisibility && finalVisibility.Message == "") {
			select {
			case seen := <-opened:
				if seen.address != target || seen.private != private {
					t.Fatalf("unexpected replacement %+v, want address=%q private=%t", seen, target, private)
				}
				tab = seen
			case rawQuery := <-requests:
				if rawQuery == query {
					hits++
				}
			case row := <-receipts:
				t.Logf("extension window receipt %+v", row)
				if row.Message == "browser extension window visibility closed" {
					finalVisibility = row
					continue
				}
				if row.Message == "browser extension private window hidden" {
					if private && blank {
						hiddenSourceID = row.SourceID
						timer := time.NewTimer(250 * time.Millisecond)
						defer timer.Stop()
						settleCheck = timer.C
					}
					continue
				}
				if row.Message == "browser extension window fallback" && !fallback {
					t.Fatalf("chrome.%s.create fell back after %d target requests: %s (%s)", api, hits, row.Cause, row.Effect)
				}
				receipt = row
			case <-settleCheck:
				settleCheck = nil
				visible, err := host.extensionWindowVisibleForWitness(hiddenSourceID)
				if err != nil || visible {
					t.Fatalf("native incognito browser %d during blank settle: visible=%t read error=%v", hiddenSourceID, visible, err)
				}
				t.Logf("native incognito browser %d is hidden during the blank settle wait", hiddenSourceID)
				checkedWhileSettling = true
			case ev := <-host.Events():
				if ev.Kind == EventConsole && ev.Handle == controls && strings.HasPrefix(ev.Console.Message, "extension API ") {
					t.Log(ev.Console.Message)
					if strings.Contains(ev.Console.Message, `"error":`) || strings.HasPrefix(ev.Console.Message, "extension API rejected ") {
						t.Fatal("extension API call failed")
					}
				}
			case <-deadline.C:
				t.Fatalf("chrome.%s.create: %d target requests, tab=%+v, receipt=%+v", api, hits, tab, receipt)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		if private && blank && (!checkedWhileSettling || hiddenSourceID != receipt.SourceID) {
			t.Fatalf("missing native hidden observation during settle: hidden browser=%d receipt=%+v", hiddenSourceID, receipt)
		}
		if wantFinalVisibility &&
			(finalVisibility.SourceID != receipt.SourceID || finalVisibility.VisibilitySample != "last_hwnd_destroyed" ||
				!finalVisibility.VisibilityObserved || finalVisibility.WindowCount < 1 || finalVisibility.VisibleMS != 0 ||
				finalVisibility.FirstShowTickMS != 0 || finalVisibility.BlockedShowCount < 1) {
			t.Fatalf("unexpected final native visibility: %+v for %+v", finalVisibility, receipt)
		}
		if fallback {
			expectedEffect := "native_window_visible"
			if private {
				expectedEffect = "native_browser_closed"
			}
			if receipt.Cause != "shell_unavailable" || receipt.Effect != expectedEffect || receipt.TabID != "" {
				t.Fatalf("unexpected fallback disposition: %+v", receipt)
			}
			if !private {
				visible, err := host.extensionWindowVisibleForWitness(receipt.SourceID)
				if err != nil || !visible {
					t.Fatalf("native source after normal fallback: visible=%t read error=%v", visible, err)
				}
			}
			if private && (receipt.Profile != "private" || receipt.SettleOutcome != "home" || receipt.SettleMS < 900) {
				t.Fatalf("private fallback did not settle and close the source: %+v", receipt)
			}
			return tab
		}
		profile := "normal"
		expectedHost := ""
		expectedEffect := "gormlin_tab_shown_native_browser_closed"
		if private {
			expectedEffect = "gormlin_private_tab_opened_native_browser_closed"
			profile = "private"
		} else if target != "" {
			expectedHost = "127.0.0.1"
		}
		if receipt.TabID != tab.id || receipt.SourceID == 0 || receipt.Profile != profile ||
			receipt.Host != expectedHost || receipt.Effect != expectedEffect {
			t.Fatalf("adoption did not confirm the expected tab, profile and native closure: %+v", receipt)
		}
		if runtime.GOOS == "windows" &&
			(!receipt.VisibilityObserved || receipt.VisibilitySample != "before_close_request" ||
				receipt.WindowCount < 1 || receipt.BlockedShowCount < 1 ||
				receipt.VisibleMS != 0 || receipt.FirstShowTickMS != 0) {
			t.Fatalf("native window show was not suppressed for this adoption: %+v", receipt)
		}
		if blank && !update && (receipt.SettleMS < 900 || receipt.SettleOutcome != "home") {
			t.Fatalf("blank create did not wait about one second: %+v", receipt)
		}
		if update && (receipt.SettleMS <= 0 || receipt.SettleMS > 1500 || receipt.SettleOutcome != "navigated") {
			t.Fatalf("blank create did not adopt the early update: %+v", receipt)
		}
		if private {
			context, err := host.ReadContext(tab.handle)
			if err != nil || context.Context != PrivateContext || context.CachePath != "" ||
				!context.SameExpected || context.SharesOtherStorage {
				t.Fatalf("private tab CEF context=%+v, err=%v", context, err)
			}
			t.Logf("private tab request context %+v", context)
		}
		return tab
	}
	t.Run("tabs", func(t *testing.T) { call(t, "tabs", "tabs", false, false, false) })
	t.Run("windows", func(t *testing.T) { call(t, "windows", "windows", false, false, false) })
	t.Run("blank", func(t *testing.T) { call(t, "blank", "tabs", false, true, false) })
	t.Run("blank-update", func(t *testing.T) { call(t, "blank-update", "tabs", false, true, true) })
	t.Run("fallback", func(t *testing.T) { call(t, "fallback", "windows", false, false, false) })
	t.Run("incognito-session", func(t *testing.T) {
		first := call(t, "incognito", "windows", true, false, false)
		assertExtensionWitnessInjection(t, ctx, host, sibling, true)
		assertExtensionWitnessInjection(t, ctx, host, first.handle, false)
		assertExtensionWitnessCookie(t, ctx, host, first.handle,
			`document.cookie = 'extension_witness=private; Path=/; SameSite=Lax'; document.cookie`, true)
		assertExtensionWitnessCookie(t, ctx, host, sibling, `document.cookie`, false)
		second := call(t, "incognito-second", "windows", true, false, false)
		assertExtensionWitnessCookie(t, ctx, host, second.handle, `document.cookie`, true)
		home := call(t, "incognito-blank", "windows", true, true, false)
		page, err := host.ReadContextEval(ctx, home.handle, nil,
			`(document.querySelector('h1')?.textContent ?? '') + ' | ' + getComputedStyle(document.documentElement).colorScheme`)
		if err != nil || page.Value != "Private Home | dark" {
			t.Fatalf("private blank create Home heading and color scheme=%q, err=%v", page.Value, err)
		}
		for _, tab := range []extensionWitnessTab{first, second, home} {
			if err := host.Close(ctx, tab.handle); err != nil {
				t.Fatalf("close private tab %s: %v", tab.id, err)
			}
		}
		fresh := call(t, "incognito-fresh", "windows", true, false, false)
		assertExtensionWitnessCookie(t, ctx, host, fresh.handle, `document.cookie`, false)
		t.Log("normal sibling and fresh private session lacked the cookie shared by earlier private tabs")
		t.Log("loopback extension content script marked the normal tab and was absent from the private tab")
	})
	t.Run("incognito-blank-fallback", func(t *testing.T) {
		failPrivateBlank.Store(true)
		defer failPrivateBlank.Store(false)
		call(t, "incognito-blank-fallback", "windows", true, true, false)
	})
}

func assertExtensionWitnessInjection(t *testing.T, ctx context.Context, host *Host, handle Handle, present bool) {
	t.Helper()
	result, err := host.ReadContextEval(ctx, handle, nil, `document.documentElement.dataset.gormlinExtensionWitness ?? ''`)
	if err != nil || (result.Value == "loaded") != present {
		t.Fatalf("browser %d extension content script present want=%t read=%q err=%v", handle, present, result.Value, err)
	}
}

func assertExtensionWitnessCookie(t *testing.T, ctx context.Context, host *Host, handle Handle, expression string, present bool) {
	t.Helper()
	result, err := host.ReadContextEval(ctx, handle, nil, expression)
	if err != nil || strings.Contains(result.Value, "extension_witness=private") != present {
		t.Fatalf("browser %d cookie present want=%t read=%q err=%v", handle, present, result.Value, err)
	}
}
