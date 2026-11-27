//go:build ceftrustedinput && windows

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

const popupWitnessOpener = `<!doctype html><meta charset=utf-8><title>Popup opener</title>
<button id="open" style="position:fixed;inset:0 auto auto 0;width:240px;height:160px">Open popup</button>
<script>
  const probe = document.body.dataset;
  document.getElementById('open').onclick = e => {
    window.probePopup = window.open('/popup?' + probe.attempt, '_blank', 'popup,width=360,height=280');
    probe.result = (e.isTrusted ? 'trusted' : 'untrusted') + (window.probePopup ? '|opened' : '|refused');
  };
  addEventListener('message', e => {
    if (e.origin === location.origin && e.source === window.probePopup && e.data === 'popup finished') {
      probe.message = e.data;
    }
  });
</script>`

func TestPrivateBrowserPopupWitness(t *testing.T) {
	if runPrivateWitnessChild(t) {
		return
	}
	var requested sync.Map
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		var page string
		switch r.URL.Path {
		case "/opener":
			page = popupWitnessOpener
		case "/popup":
			requested.Store(r.URL.RawQuery, true)
			page = `<!doctype html><title>Popup witness</title><button id="finish" onclick="` +
				`window.opener.postMessage('popup finished', location.origin); window.close()">Finish and close</button>`
		default:
			http.NotFound(w, r)
			return
		}
		if _, err := io.WriteString(w, page); err != nil {
			t.Errorf("write witness page: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	receipts := make(privatePopupWitnessReceipts, 32)
	log := slog.New(slog.NewJSONHandler(io.MultiWriter(os.Stderr, receipts), nil))
	w := startPrivateBrowserWitness(t, log)
	ctx, b, host := w.ctx, w.browser, w.host
	b.configurePrivatePopupPolicy(w.authority)
	host.SetPrivatePopupPolicy(b.privatePopupsBlocked)
	control := func(cmd seam.BrowserControlEvent, want seam.BrowserControlOutcome) seam.BrowserControlResult {
		t.Helper()
		result, err := b.BrowserControl(ctx, cmd)
		if err != nil || result.Outcome != want {
			t.Fatalf("browser control %s: outcome=%s error=%s err=%v", cmd.Action, result.Outcome, result.Error, err)
		}
		return result
	}
	state := func() seam.BrowserControlResult {
		return control(seam.BrowserControlEvent{Action: seam.BrowserActionState}, seam.BrowserOutcomeObserved)
	}
	switchTo := func(id string) {
		control(seam.BrowserControlEvent{Action: seam.BrowserActionSwitchTab, TabID: id}, seam.BrowserOutcomeAccepted)
	}
	handleFor := func(id string) cef.Handle {
		b.mu.Lock()
		defer b.mu.Unlock()
		tab := b.tabByIDLocked(id)
		if tab == nil {
			t.Fatalf("missing native handle for tab %s", id)
		}
		return tab.Handle
	}
	eval := func(handle cef.Handle, script string) string {
		t.Helper()
		result, err := host.ReadContextEval(ctx, handle, nil, script)
		if err != nil {
			t.Fatal(err)
		}
		return result.Value
	}
	open := func(handle cef.Handle, attempt, want string) {
		t.Helper()
		eval(handle, fmt.Sprintf(`(document.body.dataset.attempt = %q, document.body.dataset.result = '')`, attempt))
		if err := host.ClickContext(ctx, handle, 100, 60, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
		waitPrivatePopupValue(t, ctx, host, handle, `document.body.dataset.result || ''`, "trusted|"+want)
	}
	opened := func(openerID string) privatePopupWitnessReceipt {
		t.Helper()
		row := receipts.expect(t, ctx, "INFO", "browser private popup opened")
		if row.OpenerID != openerID || row.NewTabID == "" || row.URLHost != "127.0.0.1" || row.Millis == nil {
			t.Fatalf("malformed private popup open receipt %+v", row)
		}
		return row
	}
	refused := func(level, msg, cause, openerID string) {
		t.Helper()
		row := receipts.expect(t, ctx, level, msg)
		got := state()
		if row.OpenerID != openerID || row.NewTabID != "" || row.URLHost != "127.0.0.1" ||
			row.Cause != cause || len(got.Tabs) != 2 || len(got.Popups) != 0 || got.ActiveTabID != openerID {
			t.Fatalf("popup refusal receipt=%+v, tabs=%+v, popups=%+v", row, got.Tabs, got.Popups)
		}
	}

	normalID, err := b.createTab(ctx, server.URL+"/opener", false)
	if err != nil {
		t.Fatal(err)
	}
	normal := handleFor(normalID)
	replacement, err := b.openExtensionWindow(ctx, host, "", true)
	openerID := replacement.TabID
	if err != nil {
		t.Fatal(err)
	}
	opener := handleFor(openerID)
	if state().BlockPopupsInPrivateTabs {
		t.Fatal("Private Home started with the global popup block enabled")
	}
	for _, blocked := range []bool{true, false} {
		control(seam.BrowserControlEvent{Action: seam.BrowserActionSetPrivatePopupBlocking, TabID: openerID,
			BlockPopupsInPrivateTabs: &blocked}, seam.BrowserOutcomeAccepted)
		assertPrivatePopupSetting(t, ctx, receipts, "private_home", !blocked, blocked)
		if state().BlockPopupsInPrivateTabs != blocked || w.authority.BlockPopupsInPrivateTabs() != blocked {
			t.Fatalf("Private Home switch did not set the shared popup block to %t", blocked)
		}
	}
	off := false
	control(seam.BrowserControlEvent{Action: seam.BrowserActionSetPrivateAgentAccess, TabID: openerID, AgentReadable: &off}, seam.BrowserOutcomeAccepted)
	if err := host.NavigateContext(ctx, opener, server.URL+"/opener"); err != nil {
		t.Fatal(err)
	}
	waitPrivatePopupValue(t, ctx, host, opener, `document.title`, "Popup opener")
	waitPrivatePopupValue(t, ctx, host, normal, `document.title`, "Popup opener")
	const cookie = "private_popup_witness=secret"
	if got := eval(opener, `(document.cookie = '`+cookie+`; Path=/; SameSite=Lax', document.cookie)`); !strings.Contains(got, cookie) {
		t.Fatalf("private opener did not retain its cookie: %q", got)
	}
	if got := eval(normal, `document.cookie`); strings.Contains(got, cookie) {
		t.Fatalf("normal sibling saw the private cookie: %q", got)
	}
	open(opener, "private", "opened")
	row := opened(openerID)
	popup := handleFor(row.NewTabID)
	waitPrivatePopupValue(t, ctx, host, popup, `document.title`, "Popup witness")
	actual, err := host.ReadContext(popup)
	if err != nil || actual.Context != cef.PrivateContext || !actual.SameExpected || actual.CachePath != "" || actual.SharesOtherStorage {
		t.Fatalf("popup native request context=%+v, err=%v", actual, err)
	}
	if got := eval(popup, `document.cookie`); !strings.Contains(got, cookie) {
		t.Fatalf("private popup did not see the opener's cookie: %q", got)
	}
	switchTo(row.NewTabID)
	family := &browsertools.Family{Host: b.adapter, DOM: cefDOM{hostAdapter: b.adapter, wiring: b}, BeginAction: b.beginBrowserAgentAction,
		GuardTarget: b.guardAgentTarget, ListTabs: b.listToolTabs}
	result, err := family.Dispatch(ctx, tools.ToolCall{ID: string(seam.NewOpaqueID()), Arguments: []byte(`{"action":"read_page"}`)})
	assertPrivateWitnessRefusal(t, result, err, "agent access is off")
	if err := host.EvalContext(ctx, popup, `document.getElementById('finish').click()`); err != nil {
		t.Fatal(err)
	}
	waitPrivatePopupValue(t, ctx, host, opener, `document.body.dataset.message || ''`, "popup finished")
	waitPrivatePopupWitness(t, ctx, "popup self-close to retire its tab", func(context.Context) (bool, any) {
		s := state()
		return len(s.Tabs) == 2, s.Tabs
	})
	t.Log("private popup used the in-memory session, kept window.opener, closed itself and inherited the opener's agent access off")

	switchTo(openerID)
	on := true
	saved, err := w.authority.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: "admin",
		Patch: seam.ConfigPatch{General: &seam.GeneralPatch{BlockPopupsInPrivateTabs: &on}}})
	if err != nil || saved.Outcome != "applied" {
		t.Fatalf("Admin block setting receipt=%+v, err=%v", saved, err)
	}
	assertPrivatePopupSetting(t, ctx, receipts, "admin", false, true)
	open(opener, "blocked", "refused")
	refused("INFO", "browser private popup blocked", "user_setting", openerID)
	waitPrivatePopupWitness(t, ctx, "opener's blocked-popup notice", func(context.Context) (bool, any) {
		s := state()
		for _, tab := range s.Tabs {
			if tab.ID == openerID {
				return s.BlockPopupsInPrivateTabs && tab.Private && tab.PrivatePopupBlocked, tab
			}
		}
		return false, s.Tabs
	})
	// The same action from a normal tab still opens a framed popup, even
	// while the private-only setting is enabled.
	switchTo(normalID)
	open(normal, "normal", "opened")
	var normalPopupID int64
	waitPrivatePopupWitness(t, ctx, "normal window.open to keep its framed route", func(context.Context) (bool, any) {
		s := state()
		if len(s.Tabs) == 2 && len(s.Popups) == 1 && s.Popups[0].OpenerTabID == normalID {
			normalPopupID = s.Popups[0].ID
			return true, s.Popups
		}
		return false, s.Popups
	})
	if issued, err := host.ClosePagePopup(int(normalPopupID)); err != nil || !issued {
		t.Fatalf("close normal popup: issued=%t, err=%v", issued, err)
	}
	waitPrivatePopupWitness(t, ctx, "normal popup window close", func(context.Context) (bool, any) {
		s := state()
		return len(s.Popups) == 0, s.Popups
	})
	t.Log("normal window.open retained its framed route while private popups were blocked")

	switchTo(openerID)
	control(seam.BrowserControlEvent{Action: seam.BrowserActionAllowPrivatePopups, TabID: openerID}, seam.BrowserOutcomeAccepted)
	assertPrivatePopupSetting(t, ctx, receipts, "popup_notice", true, false)
	if state().BlockPopupsInPrivateTabs {
		t.Fatal("notice action left the global block setting enabled")
	}
	open(opener, "reallowed", "opened")
	reallowed := opened(openerID)
	control(seam.BrowserControlEvent{Action: seam.BrowserActionCloseTab, TabID: reallowed.NewTabID}, seam.BrowserOutcomeAccepted)
	waitPrivatePopupWitness(t, ctx, "reallowed popup tab close", func(context.Context) (bool, any) {
		s := state()
		return len(s.Tabs) == 2, s.Tabs
	})
	t.Log("Admin blocked the popup, the opener projected a notice, and the notice action allowed the next popup")

	switchTo(openerID)
	if err := host.DiscardPrivateSessionForWitness(); err != nil {
		t.Fatal(err)
	}
	open(opener, "missing-session", "refused")
	refused("WARN", "browser private popup refused", "private_context_unavailable", openerID)
	for _, attempt := range []string{"blocked", "missing-session"} {
		if _, hit := requested.Load(attempt); hit {
			t.Fatalf("refused popup %q reached the loopback fixture", attempt)
		}
	}
	t.Log("missing private session refused the trusted popup, emitted WARN, and created neither a tab nor a popup window")
}

func waitPrivatePopupWitness(t *testing.T, ctx context.Context, what string, check func(context.Context) (bool, any)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		ok, last := check(ctx)
		if ok {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("did not observe %s: last=%+v, err=%v", what, last, ctx.Err())
		case <-tick.C:
		}
	}
}

func waitPrivatePopupValue(t *testing.T, ctx context.Context, host *cef.Host, handle cef.Handle, script, want string) {
	t.Helper()
	waitPrivatePopupWitness(t, ctx, fmt.Sprintf("renderer value %q from browser %d", want, handle),
		func(ctx context.Context) (bool, any) {
			result, err := host.ReadContextEval(ctx, handle, nil, script)
			return err == nil && result.Value == want, fmt.Sprintf("value=%q read_error=%v", result.Value, err)
		})
}
