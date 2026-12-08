package securesignout

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/home"
)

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
