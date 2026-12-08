package securesignout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/home"
)

// fakeBrowser stands in for the secure browser. It keeps what sign-out must end: the open secure tabs and their
// pages, the secure profile's live cookies, the sealed jar on disk, and a cookie save that may still be writing it.
type fakeBrowser struct {
	mu sync.Mutex

	tabs       []*fakeTab // strip order
	active     string
	generation string   // "" when no secure session is open
	live       []string // the secure profile's cookies
	jar        []string // the sealed jar on disk; nil when there is none
	saving     []string // a save under way writes these to the jar when it settles
	prompts    map[string]bool

	holding, fenced, forcing bool
	retireErr                error
	forced                   int
	nextID                   int
	steps                    []string
}

type fakeTab struct {
	id, url string
	secure  bool
}

func (f *fakeBrowser) step(s string) { f.steps = append(f.steps, s) }

func (f *fakeBrowser) Begin(_ context.Context, _ string) (Session, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("begin")
	f.holding, f.fenced, f.forcing = true, true, true
	if f.generation == "" {
		return Session{}, false
	}
	s := Session{Generation: f.generation}
	for i, t := range f.tabs {
		if t.secure {
			s.Slots = append(s.Slots, Slot{TabID: t.id, Index: i, Active: t.id == f.active})
		}
	}
	return s, true
}

func (f *fakeBrowser) JoinSaves(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("join")
	f.settleSave()
	return nil
}

func (f *fakeBrowser) settleSave() {
	if f.saving != nil {
		f.jar, f.saving = f.saving, nil
	}
}

func (f *fakeBrowser) Replace(_ context.Context, slot Slot, url string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("replace")
	f.nextID++
	tab := &fakeTab{id: fmt.Sprintf("plain-%d", f.nextID), url: url}
	at := len(f.tabs)
	for i, t := range f.tabs {
		if t.id == slot.TabID {
			at = i
		}
	}
	f.tabs = append(f.tabs[:at], append([]*fakeTab{tab}, f.tabs[at:]...)...)
	if slot.Active {
		f.active = tab.id
	}
	return tab.id, nil
}

func (f *fakeBrowser) Retire(_ context.Context, generation string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("retire")
	if f.retireErr != nil {
		return 0, f.retireErr
	}
	if generation != f.generation {
		return 0, errors.New("not the live generation")
	}
	kept := f.tabs[:0]
	for _, t := range f.tabs {
		if !t.secure {
			kept = append(kept, t)
			continue
		}
		if f.prompts[t.id] {
			if !f.forcing {
				return f.forced, errors.New("a page declined close")
			}
			f.forced++
		}
	}
	f.tabs, f.generation, f.live = kept, "", nil
	return f.forced, nil
}

func (f *fakeBrowser) ClearJar(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("clear")
	present := f.jar != nil
	f.jar = nil
	return present, nil
}

func (f *fakeBrowser) Finish() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("finish")
	f.holding = false
	// A save left unjoined would land now, after the clear.
	f.settleSave()
}

// openSecureSession is what a new secure tab after sign-out starts from: the sealed jar's cookies.
func (f *fakeBrowser) openSecureSession() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.holding {
		return nil, errors.New("held during sign-out")
	}
	f.generation, f.live = "next", append([]string(nil), f.jar...)
	return f.live, nil
}

func capture() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

// Open secure tabs, sign out: their pages are gone, each place shows the signed-out page, the cookies (live and
// sealed) are gone, and a secure tab opened afterwards starts with nothing, so it needs a sign-in.
func TestSignOutRetiresOpenSecureTabs(t *testing.T) {
	const securePage = "https://intranet.example.test/payroll/2026?employee=7"
	f := &fakeBrowser{
		tabs: []*fakeTab{
			{id: "s1", url: securePage, secure: true},
			{id: "p1", url: "https://news.example.test/"},
			{id: "s2", url: securePage + "&tab=2", secure: true},
		},
		active:     "s2",
		generation: "g1",
		live:       []string{"idp_session", "intranet_session"},
		jar:        []string{"idp_session"},
		saving:     []string{"idp_session", "intranet_session"},
		prompts:    map[string]bool{"s2": true}, // s2's page asks "Leave this page?"
	}
	log, buf := capture()
	res := New(f, log).SignedOut("operator", true)

	if res.Broke() || res.Tabs != 2 || res.Replaced != 2 || res.ForcedLeaves != 1 || !res.JarPresent {
		t.Fatalf("result %+v", res)
	}
	var urls []string
	for _, tab := range f.tabs {
		if tab.secure {
			t.Fatalf("secure tab %s still open", tab.id)
		}
		urls = append(urls, tab.url)
	}
	want := []string{home.SecureSignedOutURL, "https://news.example.test/", home.SecureSignedOutURL}
	if strings.Join(urls, " ") != strings.Join(want, " ") {
		t.Fatalf("tabs %v, want each secure tab's place to show the signed-out page: %v", urls, want)
	}
	if f.active != f.tabs[2].id {
		t.Fatalf("active %s, want the signed-out page in the active secure tab's place", f.active)
	}
	page, _, status := home.Lookup(f.tabs[0].url)
	if status != 200 || !strings.Contains(string(page), "You signed out. Sign in to continue.") || !strings.Contains(string(page), "anything unsaved on it was discarded") {
		t.Fatalf("signed-out page %d %q", status, page)
	}
	if f.live != nil || f.jar != nil || f.generation != "" {
		t.Fatalf("live cookies %v, jar %v, generation %q: want all gone", f.live, f.jar, f.generation)
	}
	if got := strings.Join(f.steps, " "); got != "begin join replace replace retire clear finish" {
		t.Fatalf("steps %q", got)
	}
	next, err := f.openSecureSession()
	if err != nil || len(next) != 0 {
		t.Fatalf("a secure tab after sign-out starts with %v (%v), want no cookies", next, err)
	}
	line := buf.String()
	if !strings.Contains(line, "level=INFO") || !strings.Contains(line, "msg=browser.secure.signed_out") ||
		!strings.Contains(line, "tabs=2") || !strings.Contains(line, "forced_leave=1") || !strings.Contains(line, "reason=operator") {
		t.Fatalf("receipt %q", line)
	}
	if strings.Contains(line, "intranet.example.test") || strings.Contains(line, "payroll") {
		t.Fatalf("receipt carries a secure page's address: %q", line)
	}
}

// With no secure tab open, sign-out still removes a jar an earlier run saved.
func TestSignOutWithNoSecureSessionStillClearsTheJar(t *testing.T) {
	f := &fakeBrowser{jar: []string{"idp_session"}}
	log, buf := capture()
	res := New(f, log).SignedOut(expiredReason, false)
	if res.Live || !res.JarPresent || res.Broke() || f.jar != nil {
		t.Fatalf("result %+v, jar %v", res, f.jar)
	}
	if got := strings.Join(f.steps, " "); got != "begin clear finish" {
		t.Fatalf("steps %q", got)
	}
	if !strings.Contains(buf.String(), "level=INFO") || !strings.Contains(buf.String(), "session_live=false") {
		t.Fatalf("receipt %q", buf.String())
	}
}

// expiredReason is an expiry's reason, as sso reports it.
const expiredReason = "session_expired"

// A retirement that fails is an ERROR that says the secure tabs may still be open, and the jar is still cleared.
func TestSignOutThatCannotRetireSaysSo(t *testing.T) {
	f := &fakeBrowser{
		tabs:       []*fakeTab{{id: "s1", url: "https://intranet.example.test/", secure: true}},
		active:     "s1",
		generation: "g1",
		jar:        []string{"idp_session"},
		retireErr:  errors.New("native retirement blocked"),
	}
	log, buf := capture()
	res := New(f, log).SignedOut("refresh_failed: invalid_grant", false)
	if !res.Broke() || res.RetireErr == nil || f.jar != nil {
		t.Fatalf("result %+v, jar %v", res, f.jar)
	}
	line := buf.String()
	if strings.Count(line, "\n") != 1 || !strings.Contains(line, "level=ERROR") ||
		!strings.Contains(line, "secure_tabs_and_their_cookies_may_still_be_open") || !strings.Contains(line, "native retirement blocked") {
		t.Fatalf("receipt %q", line)
	}
}
