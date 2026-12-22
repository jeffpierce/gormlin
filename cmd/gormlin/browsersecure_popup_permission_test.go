package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

func (r *withheldRig) prompts() string {
	r.b.mu.Lock()
	defer r.b.mu.Unlock()
	prompts, _, _ := r.b.pageAccessLocked()
	raw, _ := json.Marshal(prompts)
	return string(raw)
}

// A popup's permission request names its site in the shell window: it needs
// the popup's own protection and the shell window's, never its opener's.
func TestSecurePopupPermissionFollowsItsOwnWindow(t *testing.T) {
	for _, answered := range []bool{false, true} {
		r := newWithheldRig(t)
		r.b.activeTabID = "sec"
		asked := pendingPagePrompt{requestID: 5, handle: 2, popupID: testPopupID, profile: cef.PagePermissionProfile{Secure: true},
			prompt: bridge.BrowserPagePermission{ID: "5", TabID: "sec", Origin: "https://" + withheldSecret, Permissions: []string{"camera"}, Popup: true}}
		if answered {
			r.b.pageAccess.recoveries = []pendingPagePrompt{asked}
		} else {
			r.b.pageAccess.prompts = []pendingPagePrompt{asked}
		}
		want := func(when string, shown bool) {
			t.Helper()
			if got := r.prompts(); strings.Contains(got, withheldSecret) != shown || (!shown && got != "[]") {
				t.Fatalf("%s: %s", when, got)
			}
		}
		r.observe(true)
		want("popup not proven, opener is", false)
		r.observePopupWindow(true)
		want("both proven", true)
		r.observe(false)
		want("popup proven, shell window not", false)
		if log := r.logs.String(); !strings.Contains(log, "cause=shell_window_not_protected") || strings.Contains(log, withheldSecret) {
			t.Fatalf("receipt:\n%s", log)
		}
		r.observe(true)
		want("both proven again", true)
		r.b.activeTabID = "normal" // drawn as a count only, and the window may go back into capture
		if got := r.prompts(); strings.Contains(got, withheldSecret) || !strings.Contains(got, `"id":"5"`) {
			t.Fatalf("behind another tab: %s", got)
		}
		r.b.activeTabID = "sec"
		r.observePopupWindow(false)
		want("popup withheld, opener shown", false)
		if !strings.Contains(r.logs.String(), "cause=popup_withheld") {
			t.Fatalf("no receipt:\n%s", r.logs)
		}
	}
}

// The window stays out of capture until the shell has painted the prompt away.
func TestSecurePopupPermissionHoldsTheExclusion(t *testing.T) {
	r := newWithheldRig(t)
	r.b.activeTabID = "sec"
	r.observe(true)
	r.observePopupWindow(true)
	r.b.pageAccess.prompts = []pendingPagePrompt{{requestID: 5, handle: 2, popupID: testPopupID, profile: cef.PagePermissionProfile{Secure: true},
		prompt: bridge.BrowserPagePermission{ID: "5", TabID: "sec", Origin: "https://" + withheldSecret}}}
	publish := func() uint64 {
		r.b.mu.Lock()
		defer r.b.mu.Unlock()
		_, seq := r.b.publishJSDialogsLocked()
		return seq
	}
	publish()
	if r.b.secure.captureText.Clear() {
		t.Fatal("the exclusion may be released while the prompt is drawn")
	}
	r.b.activeTabID = "normal"
	if !r.b.secure.captureText.Rendered(publish()) {
		t.Fatal("the exclusion is held after the prompt left the screen")
	}
}

func TestSecurePopupRequestKeepsItsPopup(t *testing.T) {
	r := newWithheldRig(t)
	r.b.admitPagePermissionOperation(cef.PagePermissionRequest{RequestID: 5, Origin: "https://popup.test", Popup: true, PopupID: testPopupID}, 2)
	if got := r.b.pageAccess.operations[5].base.popupID; got != testPopupID {
		t.Fatalf("popup id %d", got)
	}
}

func TestSecurePopupOrdinaryLeaveQuestionNamesThePopup(t *testing.T) {
	b, logs := secureProbe(t)
	b.pageAccess.respond = func(uint64, bool, string) error { return nil }
	var opener cef.Handle
	for h, tab := range b.tabs {
		if !tab.Secure {
			opener = h
			tab.URL = "https://opener.test/x"
		}
	}
	b.pageAccess.popups = []openPopup{{opener: opener, context: cef.ContentContext, BrowserPopup: bridge.BrowserPopup{ID: testPopupID, URL: "https://popup.test/y"}}}
	for id, c := range []struct {
		popupID int
		want    string
	}{{0, "https://opener.test"}, {testPopupID, "https://popup.test"}, {77, ""}} {
		b.observeJSDialog(cef.Event{Handle: opener, Kind: cef.EventJSDialog,
			JSDialog: cef.JSDialogRequest{DialogID: uint64(id + 1), Kind: cef.JSDialogBeforeUnload, Popup: c.popupID != 0, PopupID: c.popupID}})
		b.mu.Lock()
		got := b.pageAccess.dialogs[len(b.pageAccess.dialogs)-1].dialog.Origin
		b.mu.Unlock()
		if got != c.want {
			t.Fatalf("popup %d asks as %q, want %q\n%s", c.popupID, got, c.want, logs)
		}
	}
}
