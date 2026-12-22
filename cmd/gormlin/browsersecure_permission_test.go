package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

func (r *withheldRig) prompts() string {
	raw, _ := json.Marshal(r.publish().prompts)
	return string(raw)
}

func (r *withheldRig) publish() publishedPageText {
	r.b.mu.Lock()
	defer r.b.mu.Unlock()
	return r.b.publishPageTextLocked()
}

func (r *withheldRig) stage(tabID string) {
	r.b.mu.Lock()
	defer r.b.mu.Unlock()
	r.b.activeTabID, r.b.activeHandle = tabID, r.b.tabByIDLocked(tabID).Handle
}

// A popup's permission request names its site in the shell window: it needs
// the popup's own protection and the shell window's, never its opener's.
func TestSecurePopupPermissionFollowsItsOwnWindow(t *testing.T) {
	for _, answered := range []bool{false, true} {
		r := newWithheldRig(t)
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
		r.stage("normal") // drawn as a count only, and the window may go back into capture
		if got := r.prompts(); strings.Contains(got, withheldSecret) || !strings.Contains(got, `"id":"5"`) {
			t.Fatalf("behind another tab: %s", got)
		}
		r.stage("sec")
		r.observePopupWindow(false)
		want("popup withheld, opener shown", false)
		if !strings.Contains(r.logs.String(), "cause=popup_withheld") {
			t.Fatalf("no receipt:\n%s", r.logs)
		}
	}
}

// What the shell draws of a secure page is marked for its report, and the
// window stays out of capture until the shell has painted it away.
func TestSecurePageTextHoldsTheExclusion(t *testing.T) {
	ask := func(popupID int) []pendingPagePrompt {
		return []pendingPagePrompt{{requestID: 5, handle: 2, popupID: popupID, profile: cef.PagePermissionProfile{Secure: true},
			prompt: bridge.BrowserPagePermission{ID: "5", TabID: "sec", Origin: "https://" + withheldSecret}}}
	}
	for name, prompts := range map[string][]pendingPagePrompt{"address only": nil, "tab request": ask(0), "popup request": ask(testPopupID)} {
		t.Run(name, func(t *testing.T) {
			r := newWithheldRig(t)
			r.observe(true)
			r.observePopupWindow(true)
			r.b.pageAccess.prompts = prompts
			for _, p := range r.publish().prompts {
				if !p.Secure || !strings.Contains(p.Origin, withheldSecret) {
					t.Fatalf("the shell cannot tell this is a secure page's request: %+v", p)
				}
			}
			if r.b.secure.captureText.Clear() {
				t.Fatal("the exclusion may be released while the text is drawn")
			}
			r.stage("normal")
			r.b.mu.Lock()
			row := r.b.tabSnapshotsLocked()[1]
			r.b.mu.Unlock()
			if row.Title != secureTabNeutralTitle || row.URL != "" || row.FaviconURL != "" {
				t.Fatalf("a normal tab is in front and the strip still names the secure page: %+v", row)
			}
			page := r.publish()
			for _, p := range page.prompts {
				if p.Secure || p.Origin != "" {
					t.Fatalf("behind a normal tab: %+v", p)
				}
			}
			if r.b.secure.captureText.Clear() || !r.b.secure.captureText.Rendered(page.seq) {
				t.Fatal("the exclusion must end with the shell's report that the text is gone, and not before")
			}
		})
	}
}

// A closed tab's request is drawn over whichever tab is on stage. Over a
// normal tab it would name a secure site in a window that can be captured.
func TestClosedSecureTabRequestStaysOffANormalTab(t *testing.T) {
	r := newWithheldRig(t)
	r.observe(true)
	r.b.pageAccess.recoveries = []pendingPagePrompt{{requestID: 5, profile: cef.PagePermissionProfile{Secure: true},
		prompt: bridge.BrowserPagePermission{ID: "5", Origin: "https://" + withheldSecret}}}
	if got := r.prompts(); !strings.Contains(got, withheldSecret) || !strings.Contains(got, `"secure":true`) {
		t.Fatalf("over a protected secure tab: %s", got)
	}
	r.stage("normal")
	if got := r.prompts(); got != "[]" {
		t.Fatalf("over a normal tab: %s", got)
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
