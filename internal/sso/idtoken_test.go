package sso

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The ID token validator is the security contract: each case below must be
// rejected with its stable cause, and each check was confirmed to fail this
// suite when removed (see the report for st-sso).
func TestVerifyIDTokenRejects(t *testing.T) {
	f := newFakeIdP(t)
	now := time.Now()
	header := func() map[string]any { return map[string]any{"alg": "RS256", "kid": f.kid, "typ": "JWT"} }
	signIn := verifyParams{issuer: f.issuer, clientID: f.clientID, nonce: "nonce-zz", requireNonce: true, now: now}
	refresh := verifyParams{issuer: f.issuer, clientID: f.clientID, nonce: "nonce-zz", subject: "sub-zz-1", now: now}
	other := testKey(t, "other")

	cases := []struct {
		name   string
		header func(map[string]any)
		claims func(map[string]any)
		token  func(string) string // rewrites a signed token
		params verifyParams
		cause  string
	}{
		{name: "valid", params: signIn},
		{name: "tampered payload", token: swapPayload(map[string]any{"roles": []string{"Admin"}}), params: signIn, cause: "id_token_signature"},
		{name: "signed by another key", token: func(string) string {
			return signJWT(t, other, header(), f.claimsWithNonce("nonce-zz"))
		}, params: signIn, cause: "id_token_signature"},
		{name: "alg none", token: func(string) string {
			return segment(map[string]any{"alg": "none", "kid": f.kid}) + "." + segment(f.claimsWithNonce("nonce-zz")) + "."
		}, params: signIn, cause: "id_token_alg"},
		{name: "alg HS256 keyed with the public key", token: func(string) string {
			input := segment(map[string]any{"alg": "HS256", "kid": f.kid}) + "." + segment(f.claimsWithNonce("nonce-zz"))
			mac := hmac.New(sha256.New, f.key.N.Bytes())
			mac.Write([]byte(input))
			return input + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
		}, params: signIn, cause: "id_token_alg"},
		{name: "unknown kid", header: func(h map[string]any) { h["kid"] = "kid-zz-unknown" }, params: signIn, cause: "unknown_kid"},
		{name: "no kid", header: func(h map[string]any) { delete(h, "kid") }, params: signIn, cause: "unknown_kid"},
		{name: "crit header", header: func(h map[string]any) { h["crit"] = []string{"exp"} }, params: signIn, cause: "id_token_malformed"},
		{name: "wrong iss", claims: func(c map[string]any) { c["iss"] = "https://login.microsoftonline.com/other/v2.0" }, params: signIn, cause: "id_token_issuer"},
		{name: "missing iss", claims: func(c map[string]any) { delete(c, "iss") }, params: signIn, cause: "id_token_issuer"},
		{name: "wrong aud", claims: func(c map[string]any) { c["aud"] = "11111111-other-client" }, params: signIn, cause: "id_token_audience"},
		{name: "aud array with a second audience", claims: func(c map[string]any) { c["aud"] = []string{f.clientID, "other"} }, params: signIn, cause: "id_token_audience"},
		{name: "aud array of exactly the client", claims: func(c map[string]any) { c["aud"] = []string{f.clientID} }, params: signIn},
		{name: "missing aud", claims: func(c map[string]any) { delete(c, "aud") }, params: signIn, cause: "id_token_audience"},
		{name: "wrong azp", claims: func(c map[string]any) { c["azp"] = "11111111-other-client" }, params: signIn, cause: "id_token_audience"},
		{name: "expired beyond skew", claims: func(c map[string]any) { c["exp"] = now.Add(-ClockSkew - time.Second).Unix() }, params: signIn, cause: "id_token_expired"},
		{name: "expired within skew", claims: func(c map[string]any) { c["exp"] = now.Add(-ClockSkew + 10*time.Second).Unix() }, params: signIn},
		{name: "missing exp", claims: func(c map[string]any) { delete(c, "exp") }, params: signIn, cause: "id_token_expired"},
		{name: "nbf beyond skew", claims: func(c map[string]any) { c["nbf"] = now.Add(ClockSkew + time.Minute).Unix() }, params: signIn, cause: "id_token_not_yet_valid"},
		{name: "nbf within skew", claims: func(c map[string]any) { c["nbf"] = now.Add(ClockSkew - 10*time.Second).Unix() }, params: signIn},
		{name: "missing nonce at sign-in", claims: func(c map[string]any) { delete(c, "nonce") }, params: signIn, cause: "id_token_nonce"},
		{name: "mismatched nonce", claims: func(c map[string]any) { c["nonce"] = "nonce-other" }, params: signIn, cause: "id_token_nonce"},
		{name: "refresh without nonce", claims: func(c map[string]any) { delete(c, "nonce") }, params: refresh},
		{name: "refresh with another nonce", claims: func(c map[string]any) { c["nonce"] = "nonce-other" }, params: refresh, cause: "id_token_nonce"},
		{name: "refresh for another subject", claims: func(c map[string]any) { c["sub"] = "sub-zz-2" }, params: refresh, cause: "id_token_subject"},
		{name: "missing sub", claims: func(c map[string]any) { delete(c, "sub") }, params: signIn, cause: "id_token_subject"},
		{name: "roles not strings", claims: func(c map[string]any) { c["roles"] = []int{1} }, params: signIn, cause: "id_token_malformed"},
		{name: "two parts", token: func(s string) string { return s[:strings.LastIndex(s, ".")] }, params: signIn, cause: "id_token_malformed"},
	}
	keys := newKeySet(http.DefaultClient, f.srv.URL+"/keys")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, c := header(), f.claimsWithNonce("nonce-zz")
			if tc.header != nil {
				tc.header(h)
			}
			if tc.claims != nil {
				tc.claims(c)
			}
			token := signJWT(t, f.key, h, c)
			if tc.token != nil {
				token = tc.token(token)
			}
			got, err := verifyIDToken(context.Background(), keys, token, tc.params)
			if tc.cause == "" {
				if err != nil {
					t.Fatalf("want accepted, got %v", err)
				}
				if got.Subject == "" || len(got.Roles) != 1 || got.Roles[0] != "Reader" {
					t.Fatalf("claims not extracted: %+v", got)
				}
				return
			}
			var te *TokenError
			if !errors.As(err, &te) || te.Cause != tc.cause {
				t.Fatalf("want cause %s, got %v", tc.cause, err)
			}
			if strings.Contains(err.Error(), "nonce-zz") || strings.Contains(err.Error(), "ZZPSEUDO7731") {
				t.Fatalf("rejection text leaks a nonce or identity: %v", err)
			}
		})
	}
}

// An unknown kid refetches the key set exactly once; a rotated key then verifies.
func TestUnknownKIDRefetchesOnce(t *testing.T) {
	f := newFakeIdP(t)
	keys := newKeySet(http.DefaultClient, f.srv.URL+"/keys")
	params := verifyParams{issuer: f.issuer, clientID: f.clientID, nonce: "nonce-zz", requireNonce: true, now: time.Now()}
	token := signJWT(t, f.key, map[string]any{"alg": "RS256", "kid": f.kid}, f.claimsWithNonce("nonce-zz"))
	if _, err := verifyIDToken(context.Background(), keys, token, params); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyIDToken(context.Background(), keys, token, params); err != nil || f.fetches() != 1 {
		t.Fatalf("cached key: err=%v fetches=%d, want nil and 1", err, f.fetches())
	}
	bogus := signJWT(t, f.key, map[string]any{"alg": "RS256", "kid": "kid-zz-unknown"}, f.claimsWithNonce("nonce-zz"))
	if _, err := verifyIDToken(context.Background(), keys, bogus, params); err == nil || f.fetches() != 2 {
		t.Fatalf("unknown kid: err=%v fetches=%d, want unknown_kid after exactly one refetch", err, f.fetches())
	}
	f.mu.Lock()
	f.key, f.kid = testKey(t, "rotated"), "kid-2"
	f.mu.Unlock()
	rotated := signJWT(t, f.key, map[string]any{"alg": "RS256", "kid": "kid-2"}, f.claimsWithNonce("nonce-zz"))
	if _, err := verifyIDToken(context.Background(), keys, rotated, params); err != nil || f.fetches() != 3 {
		t.Fatalf("rotated key: err=%v fetches=%d", err, f.fetches())
	}
}

func (f *fakeIdP) claimsWithNonce(nonce string) map[string]any {
	c := f.claims("sub-zz-1", nonce)
	return c
}

func (f *fakeIdP) fetches() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.jwksFetches
}

func segment(v any) string {
	raw, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func swapPayload(extra map[string]any) func(string) string {
	return func(token string) string {
		parts := strings.Split(token, ".")
		raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
		var claims map[string]any
		_ = json.Unmarshal(raw, &claims)
		for k, v := range extra {
			claims[k] = v
		}
		parts[1] = segment(claims)
		return strings.Join(parts, ".")
	}
}
