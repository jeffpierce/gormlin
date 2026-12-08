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

// fakeBrowser stands in for the secure browser. It keeps what sign-out must end and what the person sees: the
// open tabs and their pages, which secure pages are on screen, the secure profile's live cookies, and the sealed
// jar on disk.
type fakeBrowser struct {
	mu sync.Mutex

	tabs       []*fakeTab // strip order
	active     string
	generation string   // "" when no secure session is open
	live       []string // the secure profile's cookies
	jar        []string // the sealed jar on disk; nil when there is none
	prompts    map[string]bool

	holding, fenced, hiding bool
	restoreFenced           bool // Finish(cleared=false): no later session restores the jar
	hideErr, retireErr      error
	clearErr                error
	forced                  int
	nextID                  int
	steps                   []string
	// atRetire is what was on screen when Retire began: the active tab's page, and any secure page shown.
	atRetire []string
}

type fakeTab struct {
	id, url string
	secure  bool
}

func (f *fakeBrowser) step(s string) { f.steps = append(f.steps, s) }

// onScreenLocked is what the person can see: the active tab's page, unless it is a hidden secure page.
func (f *fakeBrowser) onScreenLocked() []string {
	var out []string
	for _, t := range f.tabs {
		if t.id == f.active && !(t.secure && f.hiding) {
			out = append(out, t.url)
		}
	}
	return out
}

func (f *fakeBrowser) Begin(_ context.Context, _ string) (Session, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("begin")
	f.holding, f.fenced = true, true
	if f.generation == "" {
		return Session{}, false
	}
	f.hiding = true
	s := Session{Generation: f.generation, HideErr: f.hideErr}
	for i, t := range f.tabs {
		if t.secure {
			s.Slots = append(s.Slots, Slot{TabID: t.id, Index: i, Active: t.id == f.active})
		}
	}
	return s, true
}

func (f *fakeBrowser) Cover(_ context.Context, slot Slot, url string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("cover")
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
	f.atRetire = f.onScreenLocked()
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
			f.forced++ // the engine answers Leave; no page keeps the profile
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
	if f.clearErr != nil {
		return present, f.clearErr
	}
	f.jar = nil
	return present, nil
}

func (f *fakeBrowser) Show(_ context.Context, tabID, url string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("show")
	for _, t := range f.tabs {
		if t.id == tabID {
			t.url = url
			return nil
		}
	}
	return errors.New("no such tab")
}

func (f *fakeBrowser) Finish(retired, cleared bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("finish")
	if retired {
		f.holding, f.hiding = false, false
	}
	f.restoreFenced = !cleared
}

// openSecureSession is what a new secure tab after sign-out starts from: the sealed jar's cookies, unless restore
// is fenced.
func (f *fakeBrowser) openSecureSession() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.holding {
		return nil, errors.New("held: sign-out did not finish")
	}
	f.generation, f.live = "next", nil
	if !f.restoreFenced {
		f.live = append([]string(nil), f.jar...)
	}
	return f.live, nil
}

func (f *fakeBrowser) urls() []string {
	var urls []string
	for _, tab := range f.tabs {
		urls = append(urls, tab.url)
	}
	return urls
}

func capture() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

const securePage = "https://intranet.example.test/payroll/2026?employee=7"

func openSession() *fakeBrowser {
	return &fakeBrowser{
		tabs: []*fakeTab{
			{id: "s1", url: securePage, secure: true},
			{id: "p1", url: "https://news.example.test/"},
			{id: "s2", url: securePage + "&tab=2", secure: true},
		},
		active:     "s2",
		generation: "g1",
		live:       []string{"idp_session", "intranet_session"},
		jar:        []string{"idp_session"},
		prompts:    map[string]bool{"s2": true}, // s2's page asks "Leave this page?"
	}
}

var operator = End{Cause: "operator", Operator: true, Subject: "0123456789ab", SealedRemoved: true}

// Open secure tabs, sign out: their pages are gone, each place shows the signed-out page, the cookies (live and
// sealed) are gone, and a secure tab opened afterwards starts with nothing, so it needs a sign-in.
func TestSignOutRetiresOpenSecureTabs(t *testing.T) {
	f := openSession()
	log, _ := capture()
	res := New(f, log).SignedOut(operator)

	if res.Broke() || res.Tabs != 2 || res.Covered != 2 || res.Shown != 2 || res.ForcedLeaves != 1 || !res.JarPresent {
		t.Fatalf("result %+v", res)
	}
	for _, tab := range f.tabs {
		if tab.secure {
			t.Fatalf("secure tab %s still open", tab.id)
		}
	}
	want := []string{home.SecureSignedOutURL, "https://news.example.test/", home.SecureSignedOutURL}
	if got := f.urls(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("tabs %v, want each secure tab's place to show the signed-out page: %v", got, want)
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
	next, err := f.openSecureSession()
	if err != nil || len(next) != 0 {
		t.Fatalf("a secure tab after sign-out starts with %v (%v), want no cookies", next, err)
	}
}

// Dot's (a): the secure page goes off screen before anything waits, the native close runs with nothing between it
// and the hiding but the "Signing out..." cover, and no place says the page closed until it has.
func TestSignOutHidesSecurePagesBeforeAnythingWaits(t *testing.T) {
	f := openSession()
	log, _ := capture()
	New(f, log).SignedOut(operator)
	if got := strings.Join(f.steps, " "); got != "begin cover cover retire clear show show finish" {
		t.Fatalf("steps %q: want hide (begin), cover, retire, then the jar, and only then the outcome", got)
	}
	if strings.Join(f.atRetire, " ") != home.SecureSigningOutURL {
		t.Fatalf("on screen while the secure profile closed: %v, want only %q", f.atRetire, home.SecureSigningOutURL)
	}
}

// Dot's (a): a retirement that fails says so plainly, keeps the secure pages hidden and no new secure session
// starts. Nothing claims the page closed.
func TestSignOutThatCannotRetireKeepsTheContentHidden(t *testing.T) {
	f := openSession()
	f.retireErr = Fail("native_close_refused", errors.New("native retirement blocked"))
	log, buf := capture()
	res := New(f, log).SignedOut(End{Cause: "refresh_refused"})
	if res.Retired() || !res.Broke() || f.jar != nil {
		t.Fatalf("result %+v, jar %v", res, f.jar)
	}
	for _, url := range f.urls() {
		if url == home.SecureSignedOutURL {
			t.Fatalf("a place says the secure page closed, but it did not: %v", f.urls())
		}
	}
	want := []string{home.SecureSignOutFailedURL, securePage, "https://news.example.test/", home.SecureSignOutFailedURL, securePage + "&tab=2"}
	if got := f.urls(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("tabs %v, want the failed sign-out page in front of each hidden secure tab: %v", got, want)
	}
	if !f.hiding {
		t.Fatal("the secure pages came back on screen after a failed sign-out")
	}
	if _, err := f.openSecureSession(); err == nil {
		t.Fatal("a new secure session started after a failed sign-out")
	}
	page, _, _ := home.Lookup(home.SecureSignOutFailedURL)
	if !strings.Contains(string(page), "Sign-out did not finish.") || !strings.Contains(string(page), "stays hidden") {
		t.Fatalf("failed sign-out page %q", page)
	}
	line := buf.String()
	if strings.Count(line, "\n") != 1 || !strings.Contains(line, "level=ERROR") ||
		!strings.Contains(line, "secure_pages_not_confirmed_closed_and_kept_hidden") || !strings.Contains(line, "retire_cause=native_close_refused") {
		t.Fatalf("receipt %q", line)
	}
}

// Dot's (b): a jar the sign-out could not remove is never restored by a later secure session.
func TestSignOutThatCannotClearTheJarKeepsRestoreFenced(t *testing.T) {
	f := openSession()
	f.clearErr = errors.New("jar file in use")
	log, buf := capture()
	res := New(f, log).SignedOut(operator)
	if res.ClearErr == nil || !res.Broke() {
		t.Fatalf("result %+v", res)
	}
	next, err := f.openSecureSession()
	if err != nil || len(next) != 0 {
		t.Fatalf("a secure session after a failed clear restored %v (%v), want nothing", next, err)
	}
	if !strings.Contains(buf.String(), "sealed_jar_not_confirmed_removed_and_not_restored") {
		t.Fatalf("receipt %q", buf.String())
	}
}

// With no secure tab open, sign-out still removes a jar an earlier run saved.
func TestSignOutWithNoSecureSessionStillClearsTheJar(t *testing.T) {
	f := &fakeBrowser{jar: []string{"idp_session"}}
	log, buf := capture()
	res := New(f, log).SignedOut(End{Cause: "session_expired"})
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

// Dot's (d): one sign-out is one receipt, with the typed cause and the sign-in facts, and no address.
func TestSignOutIsOneReceiptWithNoAddress(t *testing.T) {
	f := openSession()
	log, buf := capture()
	New(f, log).SignedOut(operator)
	line := buf.String()
	if strings.Count(line, "\n") != 1 || !strings.Contains(line, "level=INFO") || !strings.Contains(line, "msg=browser.secure.signed_out") {
		t.Fatalf("want one INFO receipt, got %q", line)
	}
	for _, want := range []string{"cause=operator", "operator=true", "subject=0123456789ab", "sealed_session_removed=true", "tabs=2", "forced_leave=1", "retired=true", "jar_cleared=true"} {
		if !strings.Contains(line, want) {
			t.Fatalf("receipt %q lacks %s", line, want)
		}
	}
	if strings.Contains(line, "intranet.example.test") || strings.Contains(line, "payroll") || strings.Contains(line, "https://") {
		t.Fatalf("receipt carries an address: %q", line)
	}
}

// A failing step's receipt names its typed cause, never the error's own text, which can carry the page's address.
func TestAFailedSignOutReceiptCarriesTypedCausesOnly(t *testing.T) {
	f := openSession()
	f.retireErr = Fail("declined", fmt.Errorf("browser for %s still open", securePage))
	f.clearErr = fmt.Errorf("open %s/cookies: %w", securePage, context.DeadlineExceeded)
	log, buf := capture()
	New(f, log).SignedOut(operator)
	line := buf.String()
	if strings.Count(line, "\n") != 1 || !strings.Contains(line, "level=ERROR") {
		t.Fatalf("want one ERROR receipt, got %q", line)
	}
	for _, want := range []string{"retire_cause=declined", "jar_cause=timeout", "retired=false", "jar_cleared=false"} {
		if !strings.Contains(line, want) {
			t.Fatalf("receipt %q lacks %s", line, want)
		}
	}
	if strings.Contains(line, "intranet.example.test") || strings.Contains(line, "https://") || strings.Contains(line, "still open") {
		t.Fatalf("receipt carries raw error text: %q", line)
	}
}

// Dot's (a): a secure window (a popup, say) the platform did not confirm off screen is a failed sign-out step. The
// receipt is ERROR and names it by its typed cause, even though the profile then closed.
func TestASecureWindowNotConfirmedHiddenIsOneErrorReceipt(t *testing.T) {
	f := openSession()
	f.hideErr = Fail("window_not_confirmed_hidden", fmt.Errorf("popup for %s still mapped", securePage))
	log, buf := capture()
	res := New(f, log).SignedOut(operator)
	if !res.Retired() || !res.Broke() {
		t.Fatalf("want retired and broke, got retired=%v broke=%v", res.Retired(), res.Broke())
	}
	line := buf.String()
	if strings.Count(line, "\n") != 1 || !strings.Contains(line, "level=ERROR") {
		t.Fatalf("want one ERROR receipt, got %q", line)
	}
	for _, want := range []string{"hide_cause=window_not_confirmed_hidden", "a_secure_window_not_confirmed_hidden", "retired=true"} {
		if !strings.Contains(line, want) {
			t.Fatalf("receipt %q lacks %s", line, want)
		}
	}
	if strings.Contains(line, "intranet.example.test") || strings.Contains(line, "still mapped") {
		t.Fatalf("receipt carries raw error text: %q", line)
	}
}
