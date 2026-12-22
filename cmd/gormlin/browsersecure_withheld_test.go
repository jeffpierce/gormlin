package main

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/securecapture"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const withheldSecret = "ZZPSEUDO7731"

type withheldRig struct {
	b    *browserWiring
	logs *bytes.Buffer
	left []bool // the answers the native host was given, Leave as true
}

// newWithheldRig is secureProbe with a host whose capture gate can be driven.
func newWithheldRig(t *testing.T) *withheldRig {
	t.Helper()
	if !securecapture.Gated(runtime.GOOS) {
		t.Skip("only Windows withholds a secure page")
	}
	b, logs := secureProbe(t)
	b.adapter = &cefBrowserHost{host: &cef.Host{}}
	b.url, b.title = b.tabs[2].URL, b.tabs[2].Title
	r := &withheldRig{b: b, logs: logs}
	b.pageAccess.respond = func(_ uint64, accept bool, _ string) error { r.left = append(r.left, accept); return nil }
	// The gate is kept for one host: work left over would swap in this one's.
	t.Cleanup(func() { _ = b.waitBrowserSettlements(context.Background()) })
	return r
}

// withheldPage keeps the last event the shell page received.
type withheldPage struct{ last string }

func (*withheldPage) OnPageMessage(func(string, json.RawMessage)) {}
func (p *withheldPage) PostToPage(_ seam.ModuleName, _ string, payload any) error {
	raw, err := json.Marshal(payload)
	p.last = string(raw)
	return err
}

func (r *withheldRig) observe(protected bool) {
	o := securecapture.Observation{Surface: securecapture.SurfaceTopLevel, Handle: 2, WindowFound: true, Applied: protected}
	if protected {
		o.Readback = 0x11
	}
	r.b.adapter.host.ObserveSecureCapture(o)
}

func (r *withheldRig) ask(id uint64, reload bool) {
	r.b.observeJSDialog(cef.Event{Handle: 2, Kind: cef.EventJSDialog,
		JSDialog: cef.JSDialogRequest{DialogID: id, Kind: cef.JSDialogBeforeUnload, Secure: true, Reload: reload}})
}

func (r *withheldRig) operatorCloses() {
	r.b.tabCloses = map[cef.Handle]*tabCloseRequest{2: {tabID: "sec", source: "operator_close", purpose: tabClosePage,
		prompted: make(chan struct{})}}
}

func TestWithheldSecureTabClosesWhenTheOperatorClosesIt(t *testing.T) {
	for _, c := range []struct {
		name      string
		protected bool
		reload    bool
		closing   func(*withheldRig)
		want      []bool // nil: the question waits for the operator
		cause     string
	}{
		{"operator closes the tab", false, false, (*withheldRig).operatorCloses, []bool{true}, "operator_closed_tab"},
		{"operator quits", false, false, func(r *withheldRig) { r.b.shuttingDown = true }, []bool{true}, "application_closing"},
		{"navigation", false, false, func(*withheldRig) {}, []bool{false}, ""},
		{"reload while closing", false, true, (*withheldRig).operatorCloses, []bool{false}, ""},
		{"host closes the tab", false, false, func(r *withheldRig) {
			r.operatorCloses()
			r.b.tabCloses[2].purpose = tabCloseAdoptionFailure
		}, []bool{false}, ""},
		{"visible page", true, false, (*withheldRig).operatorCloses, nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newWithheldRig(t)
			r.observe(c.protected)
			c.closing(r)
			r.ask(7, c.reload)
			if !slices.Equal(r.left, c.want) {
				t.Fatalf("answers (Leave=true) = %v, want %v\n%s", r.left, c.want, r.logs)
			}
			if c.cause != "" && !strings.Contains(r.logs.String(), "cause="+c.cause) {
				t.Fatalf("no receipt with cause %s:\n%s", c.cause, r.logs)
			}
			if strings.Contains(r.logs.String(), withheldSecret) {
				t.Fatalf("log carries the title or address:\n%s", r.logs)
			}
		})
	}
}

// A background secure tab is shown for its leave question; when that show is
// what withholds it, the question is off screen and must not hold the close.
func TestQuestionHiddenByWithholdingDoesNotHoldTheClose(t *testing.T) {
	r := newWithheldRig(t)
	r.operatorCloses()
	r.b.pageAccess.dialogs = []pendingJSDialog{
		{dialogID: 7, handle: 2, secure: true, dialog: bridge.BrowserJSDialog{ID: "7", TabID: "sec", Kind: seam.BrowserJSDialogBeforeUnload}},
		{dialogID: 8, handle: 2, secure: true, dialog: bridge.BrowserJSDialog{ID: "8", TabID: "sec", Kind: seam.BrowserJSDialogConfirm}},
	}
	r.observe(true)
	r.b.answerWithheldDialogs(2)
	if r.left != nil {
		t.Fatalf("a visible page's questions were answered for the operator: %v", r.left)
	}
	r.observe(false)
	r.b.observeSecureCapture(securecapture.Change{Surface: securecapture.SurfaceTopLevel, Handle: 2, Withheld: true})
	if !slices.Equal(r.left, []bool{true, false}) {
		t.Fatalf("answers = %v, want Leave then dismiss", r.left)
	}
	if len(r.b.pageAccess.dialogs) != 0 {
		t.Fatalf("still waiting: %+v", r.b.pageAccess.dialogs)
	}
}

func TestSecureTabIdentityReachesTheShellOnlyOnceProtected(t *testing.T) {
	r := newWithheldRig(t)
	b, tab := r.b, r.b.tabs[2]
	tab.FaviconURL = "gormlin://favicon/" + withheldSecret
	tab.LoadError, tab.loadErrorCode = "load failed: x for "+tab.URL, -105
	b.lastNavigation = &seam.BrowserNavigationReceipt{OperationID: "op", RequestedURL: tab.URL,
		ObservedState: seam.BrowserObservation{URL: tab.URL, Title: tab.Title}}
	b.lastNavigationTab = tab
	b.pageAccess.popups = []openPopup{{opener: 2, BrowserPopup: bridge.BrowserPopup{ID: 9, OpenerTabID: "sec", URL: tab.URL, Title: tab.Title}}}
	b.pageAccess.prompts = []pendingPagePrompt{{handle: 2, prompt: bridge.BrowserPagePermission{ID: "1", TabID: "sec", Origin: "https://" + withheldSecret}}}
	b.secure.notice = &seam.BrowserSecureNotice{ID: "n", Code: "origin_not_in_reach", TabID: "sec", Message: secureBlockedPrefix + "https://" + withheldSecret + ". No."}
	page := &withheldPage{}
	b.SetRouter(bridge.Attach(page, bridge.Deps{Lanes: bridge.NewLanes(b.log), Log: b.log}))
	// published is the posted state event and a control reply.
	published := func() (string, []seam.BrowserTab) {
		page.last = ""
		b.postState()
		if !strings.Contains(page.last, seam.SchemaBrowserState) {
			t.Fatalf("no state event posted: %q\n%s", page.last, r.logs)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		result := bridge.BrowserControlResult{URL: b.url, Title: b.title, Navigation: b.lastNavigation, Observation: b.observationLocked()}
		b.populateLibraryLocked(&result)
		raw, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		return page.last + string(raw), result.Tabs
	}
	held := func(when, cause string) {
		t.Helper()
		out, tabs := published()
		if strings.Contains(out, withheldSecret) || strings.Contains(strings.ToLower(out), "portal.secure") {
			t.Fatalf("%s: the shell receives the secure tab's identity:\n%s", when, out)
		}
		if tabs[1].Title != secureTabNeutralTitle || !tabs[1].Secure || tabs[0].Title != "Open" {
			t.Fatalf("%s: tabs = %+v", when, tabs)
		}
		if !strings.Contains(r.logs.String(), "cause="+cause+" effect=neutral_label_published") {
			t.Fatalf("%s: no receipt:\n%s", when, r.logs)
		}
	}
	held("before any show", "capture_protection_not_confirmed_yet")
	r.observe(false)
	held("withheld", "capture_protection_failed")
	r.observe(true)
	b.adapter.host.ObserveSecureCapture(securecapture.Observation{Surface: securecapture.SurfaceTopLevel, Handle: 3, WindowFound: true, Applied: true, Readback: 0x11})
	if _, tabs := published(); tabs[1].Title != tab.Title || tabs[1].URL != tab.URL || tabs[1].FaviconURL != tab.FaviconURL {
		t.Fatalf("protected tab keeps the neutral label: %+v", tabs[1])
	}
	r.observe(false)
	r.logs.Reset()
	held("withheld again", "capture_protection_failed")
	if strings.Contains(r.logs.String(), withheldSecret) {
		t.Fatalf("log carries the title or address:\n%s", r.logs)
	}
}
