package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/securecapture"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const testPopupID = 9

func (r *withheldRig) observePopupWindow(protected bool) {
	o := securecapture.Observation{Surface: securecapture.SurfacePopupWindow, Handle: 2, BrowserID: testPopupID, WindowFound: true, Applied: protected}
	if protected {
		o.Readback = 0x11
	}
	r.b.adapter.host.ObserveSecureCapture(o)
}

func (r *withheldRig) popupAsks(req cef.JSDialogRequest) {
	req.DialogID, req.Secure, req.Popup, req.PopupID = 7, true, true, testPopupID
	r.b.observeJSDialog(cef.Event{Handle: 2, Kind: cef.EventJSDialog, JSDialog: req})
}

func (r *withheldRig) published() []bridge.BrowserJSDialog {
	r.b.mu.Lock()
	defer r.b.mu.Unlock()
	return r.b.jsDialogsLocked()
}

func TestSecurePopupLeaveQuestionFollowsItsOwnWindow(t *testing.T) {
	leave := cef.JSDialogRequest{Kind: cef.JSDialogBeforeUnload}
	closed := leave
	closed.OperatorClose = true
	reload := closed
	reload.Reload = true
	for _, c := range []struct {
		name                 string
		openerShown, visible bool
		req                  cef.JSDialogRequest
		before               func(*withheldRig)
		want                 []bool // nil: the question waits for the operator
		cause                string
	}{
		{"visible popup of a withheld tab", false, true, closed, nil, nil, ""},
		{"visible popup of a withheld tab the operator is closing", false, true, leave, (*withheldRig).operatorCloses, nil, ""},
		{"visible popup of a shown tab", true, true, closed, nil, nil, ""},
		{"withheld popup the operator closes", true, false, closed, nil, []bool{true}, "operator_closed_popup"},
		{"withheld popup of a withheld tab the operator closes", false, false, closed, nil, []bool{true}, "operator_closed_popup"},
		{"withheld popup when the operator quits", true, false, leave, func(r *withheldRig) { r.b.shuttingDown = true }, []bool{true}, "application_closing"},
		{"withheld popup navigates", true, false, leave, nil, []bool{false}, ""},
		{"withheld popup navigates while its opener closes", false, false, leave, (*withheldRig).operatorCloses, []bool{false}, ""},
		{"withheld popup reloads", true, false, reload, nil, []bool{false}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newWithheldRig(t)
			r.observe(c.openerShown)
			r.observePopupWindow(c.visible)
			if c.before != nil {
				c.before(r)
			}
			r.popupAsks(c.req)
			if !slices.Equal(r.left, c.want) {
				t.Fatalf("answers (Leave=true) = %v, want %v\n%s", r.left, c.want, r.logs)
			}
			if c.cause != "" && !strings.Contains(r.logs.String(), "cause="+c.cause) {
				t.Fatalf("no receipt with cause %s:\n%s", c.cause, r.logs)
			}
			if c.want != nil {
				return
			}
			got := r.published()
			if len(got) != 1 || got[0].ProtectionPending || got[0].Kind != seam.BrowserJSDialogBeforeUnload {
				t.Fatalf("the operator can't answer: %+v", got)
			}
			r.b.answerWithheldDialogs(2)
			if r.left != nil {
				t.Fatalf("closing the withheld opener answered its visible popup: %v", r.left)
			}
		})
	}
}

// Page text needs the popup's own protection and the shell window's, which
// draws it. The opener's protection stands in for neither.
func TestSecurePopupTextWaitsForItsOwnProtection(t *testing.T) {
	for _, kind := range []cef.JSDialogKind{cef.JSDialogAlert, cef.JSDialogConfirm, cef.JSDialogPrompt, cef.JSDialogBeforeUnload} {
		t.Run(string(kind), func(t *testing.T) {
			r := newWithheldRig(t)
			r.b.pageAccess.popups = []openPopup{{opener: 2, context: cef.SecureContext, BrowserPopup: bridge.BrowserPopup{ID: testPopupID, URL: "https://popup.test/x"}}}
			req := cef.JSDialogRequest{Kind: kind, Message: withheldSecret, DefaultText: withheldSecret}
			if kind != cef.JSDialogBeforeUnload {
				req.Origin = "https://popup.test"
			}
			held := func(when string, answerable bool) {
				t.Helper()
				got := r.published()
				raw, _ := json.Marshal(got)
				if len(got) != 1 || strings.Contains(string(raw), withheldSecret) || strings.Contains(string(raw), "popup.test") || got[0].ProtectionPending == answerable {
					t.Fatalf("%s: %s, answers %v", when, raw, r.left)
				}
			}
			r.observe(true)
			r.popupAsks(req)
			held("popup not proven, opener is", false)
			r.observe(false)
			r.observePopupWindow(true)
			held("popup proven, shell window not", kind == cef.JSDialogBeforeUnload)
			r.observe(true)
			if got := r.published(); len(got) != 1 || !got[0].Secure || got[0].Message != withheldSecret || got[0].Origin != "https://popup.test" {
				t.Fatalf("both proven: %+v", got)
			}
			r.observePopupWindow(false)
			if got := r.published(); len(got) != 0 {
				t.Fatalf("a withheld popup's dialog is on screen: %+v", got)
			}
			if r.left != nil || strings.Contains(r.logs.String(), withheldSecret) {
				t.Fatalf("answers %v, logs:\n%s", r.left, r.logs)
			}
		})
	}
}

func TestSecurePopupLabelWaitsForItsOwnProtection(t *testing.T) {
	r := newWithheldRig(t)
	p := openPopup{opener: 2, context: cef.SecureContext, BrowserPopup: bridge.BrowserPopup{ID: testPopupID, URL: "https://popup.test/x", Title: withheldSecret}}
	label := func() string { r.b.mu.Lock(); defer r.b.mu.Unlock(); return r.b.publishedPopupLocked(p).Title }
	r.observe(true)
	if got := label(); got != securePopupNeutralTitle {
		t.Fatalf("title %q published before the popup's own protection", got)
	}
	r.observePopupWindow(true)
	if got := label(); got != withheldSecret {
		t.Fatalf("protected popup labelled %q", got)
	}
	r.observe(false)
	if got := label(); got != securePopupNeutralTitle {
		t.Fatalf("title %q published into a shell window that is not protected", got)
	}
}
