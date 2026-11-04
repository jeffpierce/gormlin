package sso

import (
	"errors"
	"testing"
)

func mustOrigin(t *testing.T, raw string) Origin {
	t.Helper()
	o, err := ParseOrigin(raw)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestReachDecisionTable(t *testing.T) {
	policy, err := ParseSettings(Settings{SSO: SSOSettings{Issuer: "https://login.microsoftonline.com/tenant-zz/v2.0", ClientID: "client-zz"},
		Reach: []ReachRule{
			{Role: "Claims.Reader", Origins: []string{"https://claims.example.test", "https://portal.example.test:8443"}},
			{Role: "Billing", Origins: []string{"https://billing.example.test"}},
		}})
	if err != nil {
		t.Fatal(err)
	}
	unconfigured, _ := ParseSettings(Settings{})
	idp := idpOrigins(policy, "https://login.microsoftonline.com/tenant-zz/oauth2/v2.0/authorize")
	callback := []Origin{mustOrigin(t, "http://127.0.0.1:53111")}
	reader := []string{"Claims.Reader"}

	rows := []struct {
		name    string
		in      reachInput
		allowed bool
		cause   string
		rule    string
	}{
		{"invalid settings fail closed with their own cause", reachInput{policyErr: errors.New("bad"), origin: "https://claims.example.test", signedIn: true, roles: reader}, false, CauseConfigInvalid, RuleConfigInvalid},
		{"not configured is unrestricted", reachInput{policy: unconfigured, origin: "https://claims.example.test"}, true, CauseNotConfigured, RuleNotConfigured},
		{"signed out: role origin", reachInput{policy: policy, idp: idp, origin: "https://claims.example.test"}, false, CauseSignedOut, RuleSignedOut},
		{"signed out: idp origin", reachInput{policy: policy, idp: idp, origin: "https://login.microsoftonline.com"}, true, CauseIdPOrigin, RuleIdPOrigin},
		{"signed out: idp origin with default port", reachInput{policy: policy, idp: idp, origin: "https://LOGIN.microsoftonline.com:443"}, true, CauseIdPOrigin, RuleIdPOrigin},
		{"signed out: sign-in callback", reachInput{policy: policy, idp: idp, callbacks: callback, origin: "http://127.0.0.1:53111"}, true, CauseSignInCallback, RuleSignInCallback},
		{"signed out: another loopback port", reachInput{policy: policy, idp: idp, callbacks: callback, origin: "http://127.0.0.1:53112"}, false, CauseSignedOut, RuleSignedOut},
		{"signed out: invalid origin", reachInput{policy: policy, idp: idp, origin: "https://claims.example.test/path"}, false, CauseSignedOut, RuleOriginInvalid},
		{"signed in: own role origin", reachInput{policy: policy, idp: idp, signedIn: true, roles: reader, origin: "https://claims.example.test"}, true, CauseInReach, RuleInReach},
		{"signed in: own role origin with port", reachInput{policy: policy, idp: idp, signedIn: true, roles: reader, origin: "https://portal.example.test:8443"}, true, CauseInReach, RuleInReach},
		{"signed in: same host, other port", reachInput{policy: policy, idp: idp, signedIn: true, roles: reader, origin: "https://portal.example.test"}, false, CauseNotInReach, RuleNotInReach},
		{"signed in: http downgrade of a role origin", reachInput{policy: policy, idp: idp, signedIn: true, roles: reader, origin: "http://claims.example.test"}, false, CauseNotInReach, RuleOriginInvalid},
		{"signed in: another role's origin", reachInput{policy: policy, idp: idp, signedIn: true, roles: reader, origin: "https://billing.example.test"}, false, CauseNotInReach, RuleNotInReach},
		{"signed in: union of two roles", reachInput{policy: policy, idp: idp, signedIn: true, roles: []string{"Claims.Reader", "Billing"}, origin: "https://billing.example.test"}, true, CauseInReach, RuleInReach},
		{"signed in: no roles", reachInput{policy: policy, idp: idp, signedIn: true, origin: "https://claims.example.test"}, false, CauseNotInReach, RuleNotInReach},
		{"signed in: role not in policy", reachInput{policy: policy, idp: idp, signedIn: true, roles: []string{"Other"}, origin: "https://claims.example.test"}, false, CauseNotInReach, RuleNotInReach},
		{"signed in: role names are case sensitive", reachInput{policy: policy, idp: idp, signedIn: true, roles: []string{"claims.reader"}, origin: "https://claims.example.test"}, false, CauseNotInReach, RuleNotInReach},
		{"signed in: idp origin", reachInput{policy: policy, idp: idp, signedIn: true, roles: reader, origin: "https://login.microsoftonline.com"}, true, CauseIdPOrigin, RuleIdPOrigin},
		{"signed in: subdomain is not the origin", reachInput{policy: policy, idp: idp, signedIn: true, roles: reader, origin: "https://evil.claims.example.test"}, false, CauseNotInReach, RuleNotInReach},
		{"signed in: suffix trick", reachInput{policy: policy, idp: idp, signedIn: true, roles: reader, origin: "https://claims.example.test.evil.test"}, false, CauseNotInReach, RuleNotInReach},
		{"signed in: invalid origin", reachInput{policy: policy, idp: idp, signedIn: true, roles: reader, origin: "about:blank"}, false, CauseNotInReach, RuleOriginInvalid},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			got := decide(row.in)
			if got.Allowed != row.allowed || got.Cause != row.cause || got.Rule != row.rule {
				t.Fatalf("got %+v, want allowed=%v cause=%q rule=%q", got, row.allowed, row.cause, row.rule)
			}
		})
	}
}

func TestIdPOrigins(t *testing.T) {
	entra, _ := ParseSettings(Settings{SSO: SSOSettings{Issuer: "https://sts.windows.net/tenant-zz/", ClientID: "c"}})
	got := idpOrigins(entra, "https://login.microsoftonline.com/tenant-zz/oauth2/authorize")
	want := []string{"https://sts.windows.net", "https://login.microsoftonline.com", "https://login.microsoftonline.com"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	generic, _ := ParseSettings(Settings{SSO: SSOSettings{Issuer: "https://idp.example.test", ClientID: "c"}})
	if got := idpOrigins(generic, ""); len(got) != 1 || got[0].String() != "https://idp.example.test" {
		t.Fatalf("generic issuer: got %v", got)
	}
}
