package sso

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// Dot's (c): every path that ends the signed-in state tells the secure browser, which retires what it opened.
// These use only what the authority had before, so they show the gap on the code as it was.

// At startup, a sealed sign-in that cannot be read is deleted. What it opened in an earlier run (the secure cookie
// jar) must end with it.
func TestStartupWithAnUnreadableSealedSessionEndsIt(t *testing.T) {
	r := newFlowRig(t)
	r.vault.plain = []byte("not a sealed session")
	ends := &endRecorder{}
	r.a.SetSessionEndSink(ends.record)
	r.a.Start()
	if got := ends.list(); len(got) != 1 || got[0].Operator {
		t.Fatalf("session ends %+v, want one", got)
	}
	if r.vault.plain != nil {
		t.Fatal("the unreadable sealed session stayed")
	}
}

// At startup, a sealed sign-in for another provider or client is deleted, and ends what it opened.
func TestStartupWithASealedSessionForAnotherProviderEndsIt(t *testing.T) {
	r := newFlowRig(t)
	sealed, _ := json.Marshal(sealedSession{Version: 1, Issuer: "https://other-idp.example.test", ClientID: "other",
		Sub: "sub-zz-1", RefreshToken: "zzrefresh-other"})
	r.vault.plain = sealed
	ends := &endRecorder{}
	r.a.SetSessionEndSink(ends.record)
	r.a.Start()
	if got := ends.list(); len(got) != 1 || got[0].Operator {
		t.Fatalf("session ends %+v, want one", got)
	}
}

// A hand edit on disk that names another client ends the session when the settings follower reads it, as a save
// in Admin does. It must not wait for the next refresh or the token's expiry.
func TestProviderChangedOnDiskEndsTheSession(t *testing.T) {
	r := newFlowRig(t)
	ends := &endRecorder{}
	r.a.SetSessionEndSink(ends.record)
	r.signIn(t)
	settings := r.a.View("").Settings
	settings.SSO.ClientID = "another-client"
	if err := r.sec.Write(SectionName, settings); err != nil {
		t.Fatal(err)
	}
	r.a.cfg.Store.Refresh() // the settings files watch saw the edit
	waitFor(t, func() bool { return len(ends.list()) == 1 })
	if got := ends.list(); got[0].Operator {
		t.Fatalf("session ends %+v", got)
	}
}

// The session ends at its ID token's exact expiry, not up to a poll interval later. The poll is only a backstop,
// set here to an hour so only the exact timer can end it in time.
func TestExpiryEndsTheSessionAtTheTokensExactExpiry(t *testing.T) {
	defer func(every time.Duration) { expiryCheckEvery = every }(expiryCheckEvery)
	expiryCheckEvery = time.Hour
	r := newFlowRig(t)
	ends := &endRecorder{}
	r.a.SetSessionEndSink(ends.record)
	r.signIn(t)
	expiry := installShortLived(r.a, 60*time.Millisecond)
	waitFor(t, func() bool { return len(ends.list()) == 1 })
	if late := time.Since(expiry); late > 2*time.Second {
		t.Fatalf("the session ended %v after its token expired", late)
	}
	if d := r.a.Decide("https://claims.example.test"); d.Allowed {
		t.Fatalf("after expiry: %+v", d)
	}
}

// A refresh re-arms the expiry: the old token's expiry does not end the refreshed session.
func TestRefreshReArmsTheExpiry(t *testing.T) {
	defer func(every time.Duration) { expiryCheckEvery = every }(expiryCheckEvery)
	expiryCheckEvery = time.Hour
	r := newFlowRig(t)
	ends := &endRecorder{}
	r.a.SetSessionEndSink(ends.record)
	r.signIn(t)
	installShortLived(r.a, 60*time.Millisecond)
	installShortLived(r.a, time.Hour) // the refresh, with a fresh token
	time.Sleep(300 * time.Millisecond)
	if got := ends.list(); len(got) != 0 {
		t.Fatalf("the refreshed session ended at the old token's expiry: %+v", got)
	}
}

// installShortLived installs the current session again with an ID token that expires after ttl, as a refresh
// installs a renewed one, and returns that expiry.
func installShortLived(a *Authority, ttl time.Duration) time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	next := *a.session
	next.claims.Expiry = a.now().Add(ttl)
	next.accessExpiry = next.claims.Expiry
	a.installLocked(&next)
	a.timer.Stop() // only the expiry is under test, not the refresh
	return next.claims.Expiry
}

// Dot's (d): with the secure browser's sink set, the end's one receipt is the browser's, so the authority logs no
// sign-out receipt of its own.
func TestASessionEndWithASinkLogsNoSecondReceipt(t *testing.T) {
	r := newFlowRig(t)
	ends := &endRecorder{}
	r.a.SetSessionEndSink(ends.record)
	r.signIn(t)
	r.a.SignOut(context.Background(), "operator")
	if got := ends.list(); len(got) != 1 {
		t.Fatalf("session ends %+v", got)
	}
	if r.logs.String() == "" {
		t.Fatal("no logs captured")
	}
	if containsReceipt(r.logs.String(), "sso.sign_out") {
		t.Fatalf("the authority logged its own sign-out receipt beside the browser's:\n%s", r.logs.String())
	}
}

func containsReceipt(logs, msg string) bool {
	for i := 0; i+len("msg="+msg) <= len(logs); i++ {
		if logs[i:i+len("msg="+msg)] == "msg="+msg {
			return true
		}
	}
	return false
}
