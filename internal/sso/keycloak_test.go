package sso

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Tonight's witness IdP is Keycloak 26 on http://127.0.0.1:8180: an http
// issuer is valid only on loopback, and its origin is the IdP origin.
func TestKeycloakLoopbackIssuer(t *testing.T) {
	for _, issuer := range []string{"http://127.0.0.1:8180/realms/gormlin", "http://localhost:8180/realms/gormlin"} {
		if _, err := ParseSettings(Settings{SSO: SSOSettings{Issuer: issuer, ClientID: "gormlin"}}); err != nil {
			t.Errorf("loopback http issuer %s refused: %v", issuer, err)
		}
	}
	for _, issuer := range []string{"http://keycloak.example.test/realms/gormlin", "http://192.168.1.5:8180/realms/gormlin", "http://127.0.0.2:8180/realms/gormlin"} {
		if _, err := ParseSettings(Settings{SSO: SSOSettings{Issuer: issuer, ClientID: "gormlin"}}); err == nil || !strings.Contains(err.Error(), "http is allowed only") {
			t.Errorf("non-loopback http issuer %s: got %v, want refused", issuer, err)
		}
	}
	policy, err := ParseSettings(Settings{SSO: SSOSettings{Issuer: "http://127.0.0.1:8180/realms/gormlin", ClientID: "gormlin"}})
	if err != nil {
		t.Fatal(err)
	}
	idp := idpOrigins(policy, "http://127.0.0.1:8180/realms/gormlin/protocol/openid-connect/auth")
	for origin, want := range map[string]Decision{
		"http://127.0.0.1:8180":  {Allowed: true, Cause: CauseIdPOrigin, Rule: RuleIdPOrigin},
		"http://127.0.0.1:8181":  {Cause: CauseSignedOut, Rule: RuleSignedOut},
		"https://127.0.0.1:8180": {Cause: CauseSignedOut, Rule: RuleSignedOut},
		"http://localhost:8180":  {Cause: CauseSignedOut, Rule: RuleSignedOut},
	} {
		if got := decide(reachInput{policy: policy, idp: idp, origin: origin}); got != want {
			t.Errorf("%s: got %+v, want %+v", origin, got, want)
		}
	}
}

// Keycloak sends no oid and no tid: neither is required, and the log subject
// falls back to sub. With an oid, the subject is the oid's hash alone.
func TestSubjectWithoutOID(t *testing.T) {
	f := newFakeIdP(t)
	f.keycloak, f.roles = true, nil
	keys := newKeySet(http.DefaultClient, f.srv.URL+"/keys")
	token := signJWT(t, f.key, map[string]any{"alg": "RS256", "kid": f.kid, "typ": "JWT"}, f.claims("sub-zz-1", "nonce-zz"))
	got, err := verifyIDToken(context.Background(), keys, token, verifyParams{issuer: f.issuer, clientID: f.clientID, nonce: "nonce-zz", requireNonce: true, now: time.Now()})
	if err != nil {
		t.Fatalf("a token without oid, tid or roles must verify: %v", err)
	}
	if got.ObjectID != "" || got.Roles == nil || len(got.Roles) != 0 {
		t.Fatalf("claims: %+v", got)
	}
	if subjectRef(got) != hashRef("sub:sub-zz-1") || subjectRef(idClaims{Subject: "sub-a"}) == subjectRef(idClaims{Subject: "sub-b"}) {
		t.Fatalf("subject %s must be sha256(\"sub:\"+sub)[:12] when there is no oid", subjectRef(got))
	}
	if subjectRef(idClaims{ObjectID: "oid-a", Subject: "x"}) != hashRef("oid-a") {
		t.Fatal("with an oid, the subject is sha256(oid)[:12], whatever sub is")
	}
}

// zz-noreach: signed in with no roles claim at all, so nothing is in reach;
// zz-reach: the SecureBrowse.Test role reaches its origin.
func TestKeycloakShapedSignIn(t *testing.T) {
	for _, tc := range []struct {
		name    string
		roles   []string
		allowed bool
	}{{"no roles claim", nil, false}, {"SecureBrowse.Test", []string{"SecureBrowse.Test"}, true}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFlowRig(t)
			r.f.keycloak, r.f.roles = true, tc.roles
			if err := r.sec.Write(SectionName, r.f.policy(t, ReachRule{Role: "SecureBrowse.Test", Origins: []string{"https://claims.example.test"}}).Settings()); err != nil {
				t.Fatal(err)
			}
			r.a.cfg.Store.Refresh() // the settings watcher publishes this hand edit before the next decision
			r.signIn(t)
			view := r.a.View("").Session
			if view.State != StateSignedIn || len(view.Roles) != len(tc.roles) || len(view.ReachOrigins) != len(tc.roles) {
				t.Fatalf("view: %+v", view)
			}
			d := r.a.Decide("https://claims.example.test")
			if d.Allowed != tc.allowed || !tc.allowed && d.Cause != CauseNotInReach {
				t.Fatalf("role origin: %+v", d)
			}
			if d := r.a.Decide(strings.TrimSuffix(r.f.srv.URL, "/")); !d.Allowed || d.Cause != CauseIdPOrigin {
				t.Fatalf("IdP origin while signed in: %+v", d)
			}
			r.a.mu.Lock()
			gen := r.a.gen
			r.a.mu.Unlock()
			r.a.refresh(gen)
			if s := r.a.View("").Session; s.State != StateSignedIn {
				t.Fatalf("refresh: %+v", s)
			}
			r.assertLogs(t, "sso.sign_in.completed", "sso.refresh.completed")
		})
	}
}
