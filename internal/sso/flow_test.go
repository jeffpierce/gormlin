package sso

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type flowRig struct {
	f      *fakeIdP
	sec    *memorySection
	vault  *memoryVault
	sealed Vault // when set, used instead of vault
	logs   *syncBuffer
	pages  chan string
	a      *Authority
}

func newFlowRig(t *testing.T) *flowRig {
	f := newFakeIdP(t)
	r := &flowRig{f: f, sec: &memorySection{}, vault: &memoryVault{}, logs: &syncBuffer{}, pages: make(chan string, 4)}
	if err := r.sec.Write(SectionName, f.policy(t, ReachRule{Role: "Reader", Origins: []string{"https://claims.example.test"}}).Settings()); err != nil {
		t.Fatal(err)
	}
	r.a = r.authority(t)
	return r
}

func (r *flowRig) authority(t *testing.T) *Authority {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	log := slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var vault Vault = r.vault
	if r.sealed != nil {
		vault = r.sealed
	}
	return New(Config{Store: NewStore(r.sec, log), Vault: vault, Lifetime: ctx, Log: log,
		Open: func(_ context.Context, url string) error { go r.browse(url); return nil }})
}

// browse is the secure tab: it follows the authorize redirect to the loopback
// callback and on to the result page.
func (r *flowRig) browse(url string) {
	resp, err := http.Get(url)
	if err != nil {
		r.pages <- "error: " + err.Error()
		return
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	r.pages <- resp.Request.URL.Path + " " + string(body)
}

func (r *flowRig) signIn(t *testing.T) {
	t.Helper()
	if err := r.a.SignIn(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case page := <-r.pages:
		if !strings.HasPrefix(page, resultPath+" ") || !strings.Contains(page, "Signed in.") {
			t.Fatalf("result page: %s", page)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("sign-in did not finish")
	}
}

func TestSignInRefreshRestoreSignOut(t *testing.T) {
	r := newFlowRig(t)
	if d := r.a.Decide("https://claims.example.test"); d.Allowed || d.Cause != CauseSignedOut {
		t.Fatalf("before sign-in: %+v", d)
	}
	r.signIn(t)
	view := r.a.View("")
	if view.Session.State != StateSignedIn || view.Session.PreferredUsername != "zzpseudo7731@example.test" || len(view.Session.Roles) != 1 ||
		len(view.Session.ReachOrigins) != 1 || view.Session.ExpiresAt == "" {
		t.Fatalf("signed-in view: %+v", view.Session)
	}
	if d := r.a.Decide("https://claims.example.test"); !d.Allowed || d.Rule != RuleInReach {
		t.Fatalf("role origin: %+v", d)
	}
	if d := r.a.Decide("https://billing.example.test"); d.Allowed || d.Cause != CauseNotInReach {
		t.Fatalf("other origin: %+v", d)
	}
	if !strings.Contains(string(r.vault.plain), `"refresh_token":"zzrefresh-`) {
		t.Fatal("refresh token was not sealed")
	}
	waitFor(t, func() bool { r.a.mu.Lock(); defer r.a.mu.Unlock(); return len(r.a.loops) == 0 })

	// A refresh rotates the sealed refresh token and keeps the identity.
	sealed := string(r.vault.plain)
	r.a.mu.Lock()
	gen := r.a.gen
	r.a.mu.Unlock()
	r.a.refresh(gen)
	if r.a.View("").Session.State != StateSignedIn || string(r.vault.plain) == sealed {
		t.Fatalf("refresh did not renew the session: %+v", r.a.View("").Session)
	}

	// A restart restores the session from the sealed refresh token.
	restarted := r.authority(t)
	restarted.Start()
	waitFor(t, func() bool { return restarted.View("").Session.State == StateSignedIn })
	if d := restarted.Decide("https://claims.example.test"); !d.Allowed {
		t.Fatalf("restored session: %+v", d)
	}

	// Sign-out clears memory and the sealed state.
	restarted.SignOut(context.Background(), "operator")
	if restarted.View("").Session.State != StateSignedOut || r.vault.plain != nil {
		t.Fatalf("after sign-out: %+v sealed=%q", restarted.View("").Session, r.vault.plain)
	}
	if d := restarted.Decide("https://claims.example.test"); d.Allowed || d.Cause != CauseSignedOut {
		t.Fatalf("after sign-out: %+v", d)
	}
	if d := restarted.Decide("https://login.microsoftonline.com"); d.Allowed {
		t.Fatalf("a non-Entra issuer must not open login.microsoftonline.com: %+v", d)
	}
	r.assertLogs(t, "sso.sign_in.started", "sso.sign_in.completed", "sso.refresh.completed", "sso.sign_out", "sso.reach.decision")
}

func TestRefreshFailureSignsOut(t *testing.T) {
	r := newFlowRig(t)
	r.signIn(t)
	r.f.mu.Lock()
	r.f.tokenStatus = http.StatusBadRequest
	r.f.mu.Unlock()
	r.a.mu.Lock()
	gen := r.a.gen
	r.a.mu.Unlock()
	r.a.refresh(gen)
	view := r.a.View("").Session
	if view.State != StateSignedOut || !strings.Contains(view.Cause, "invalid_grant (AADSTS70008)") || r.vault.plain != nil {
		t.Fatalf("after a refused refresh: %+v sealed=%q", view, r.vault.plain)
	}
	r.assertLogs(t, "sso.refresh.failed", "sso.sign_out")
}

func TestOnePendingSignIn(t *testing.T) {
	r := newFlowRig(t)
	r.a.cfg.Open = func(context.Context, string) error { return nil } // the tab never returns
	if err := r.a.SignIn(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := r.a.SignIn(context.Background()); err == nil || !strings.HasPrefix(err.Error(), "sign_in_pending") {
		t.Fatalf("second sign-in: %v", err)
	}
	if r.a.View("").Session.State != StateSigningIn {
		t.Fatal("not signing in")
	}
	r.a.CancelSignIn("cancelled_by_operator")
	view := r.a.View("").Session
	if view.State != StateSignedOut || !strings.HasPrefix(view.Cause, "cancelled_by_operator") {
		t.Fatalf("after cancel: %+v", view)
	}
	r.assertLogs(t, "sso.sign_in.failed")
}

func (r *flowRig) assertLogs(t *testing.T, receipts ...string) {
	t.Helper()
	logs := r.logs.String()
	if testing.Verbose() {
		t.Log("\n" + logs)
	}
	for _, receipt := range receipts {
		if !strings.Contains(logs, "msg="+receipt) {
			t.Errorf("missing receipt %s", receipt)
		}
	}
	for _, secret := range []string{"ZZPSEUDO7731", "zzpseudo7731", "zzrefresh-", "zzaccess-", "code=", "sub-zz-1", "oid-zz-1"} {
		if strings.Contains(logs, secret) {
			t.Errorf("logs contain %q", secret)
		}
	}
	if strings.Contains(logs, "msg=sso.sign_in.completed") && !strings.Contains(logs, "subject="+subjectRef(idClaims{ObjectID: "oid-zz-1"})) {
		t.Error("receipts do not name the hashed subject")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
