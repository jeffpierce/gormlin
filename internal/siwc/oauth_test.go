package siwc

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestLocalAuthorizationAndRefresh(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	b64 := func(v any) string { b, _ := json.Marshal(v); return enc(b) }
	sign := func(nonce, sub string) string {
		h := b64(map[string]any{"alg": "RS256", "kid": "fixture"})
		p := b64(map[string]any{"iss": issuer, "aud": "issued-client", "sub": sub, "exp": time.Now().Add(time.Hour).Unix(), "nonce": nonce})
		digest := sha256.Sum256([]byte(h + "." + p))
		s, e := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if e != nil {
			t.Fatal(e)
		}
		return h + "." + p + "." + enc(s)
	}
	nonce := ""
	subject := "account-1"
	refreshCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jwks":
			json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{"kid": "fixture", "kty": "RSA", "alg": "RS256", "use": "sig", "n": enc(key.N.Bytes()), "e": enc(big.NewInt(int64(key.E)).Bytes())}}})
		case "/token":
			if e := r.ParseForm(); e != nil {
				t.Error(e)
			}
			if r.Form.Get("client_id") != "issued-client" || r.Form.Get("resource") != resource {
				t.Errorf("wrong exchange: %v", r.Form)
			}
			if r.Form.Get("grant_type") == "refresh_token" {
				if r.Form.Get("refresh_token") != "rotate-0" {
					t.Error("stale refresh token")
				}
				refreshCount++
				json.NewEncoder(w).Encode(map[string]any{"access_token": "access-1", "refresh_token": "rotate-1", "token_type": "Bearer", "expires_in": 3600})
				return
			}
			if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "code" || r.Form.Get("code_verifier") == "" {
				t.Error("invalid code exchange")
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "access-0", "refresh_token": "rotate-0", "id_token": sign(nonce, subject), "token_type": "Bearer", "expires_in": 3600, "scope": "openid chatgpt.tokens.use.direct"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := client{http: server.Client(), authorize: server.URL + "/authorize", token: server.URL + "/token", jwks: server.URL + "/jwks"}
	open := func(raw string) error {
		u, e := url.Parse(raw)
		if e != nil {
			return e
		}
		q := u.Query()
		nonce = q.Get("nonce")
		if q.Get("client_id") != "dynamic_agent_client" || q.Get("agent_name_hint") != "Gormlin" || q.Get("ext_agent_host_id") != "host-1" || q.Get("code_challenge_method") != "S256" {
			t.Error("invalid authorization request")
		}
		callback, e := url.Parse(q.Get("redirect_uri"))
		if e != nil {
			return e
		}
		cb := callback.Query()
		cb.Set("state", q.Get("state"))
		cb.Set("code", "code")
		cb.Set("client_id", "issued-client")
		callback.RawQuery = cb.Encode()
		resp, e := server.Client().Get(callback.String())
		if e != nil {
			return e
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("callback HTTP %d", resp.StatusCode)
		}
		return nil
	}
	s, err := c.signIn(context.Background(), "host-1", nil, open)
	if err != nil {
		t.Fatal(err)
	}
	if s.ClientID != "issued-client" || s.Subject != "account-1" || !s.CanUseDirect() || s.ExpiresAt.Before(time.Now()) {
		t.Fatalf("invalid session: %+v", s)
	}
	next, err := c.refresh(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	if next.RefreshToken != "rotate-1" || next.AccessToken != "access-1" || next.IDToken != s.IDToken || !next.CanUseDirect() || refreshCount != 1 {
		t.Fatal("refresh did not replace token set")
	}
	subject = "account-2"
	_, err = c.signIn(context.Background(), "host-1", &s, func(raw string) error {
		u, _ := url.Parse(raw)
		q := u.Query()
		if q.Get("client_id") != "issued-client" || q.Get("agent_name_hint") != "" || q.Get("id_token_hint") != s.IDToken {
			t.Error("prior registration not reused")
		}
		nonce = q.Get("nonce")
		cb, _ := url.Parse(q.Get("redirect_uri"))
		v := cb.Query()
		v.Set("state", q.Get("state"))
		v.Set("code", "code")
		cb.RawQuery = v.Encode()
		resp, e := http.Get(cb.String())
		if e != nil {
			return e
		}
		resp.Body.Close()
		return nil
	})
	if !errors.Is(err, ErrIdentity) {
		t.Fatalf("expected identity verification refusal, got %v", err)
	}
}

func TestInvalidStateAndTerminalRefresh(t *testing.T) {
	c := client{http: &http.Client{Timeout: time.Second}, authorize: "http://localhost/authorize", token: "http://localhost/token"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := c.signIn(ctx, "host", nil, func(raw string) error {
		u, _ := url.Parse(raw)
		cb, _ := url.Parse(u.Query().Get("redirect_uri"))
		v := cb.Query()
		v.Set("state", "wrong")
		v.Set("code", "code")
		cb.RawQuery = v.Encode()
		resp, e := http.Get(cb.String())
		if e != nil {
			return e
		}
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("state mismatch returned %d", resp.StatusCode)
		}
		return errors.New("stop")
	})
	if err == nil || !strings.Contains(err.Error(), "browser opener failed") {
		t.Fatalf("unexpected result: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		w.Write([]byte(`{"error":"invalid_grant"}`))
	}))
	defer srv.Close()
	c.token = srv.URL
	_, err = c.refresh(context.Background(), Session{ClientID: "issued", Subject: "sub", RefreshToken: "old"})
	if !errors.Is(err, ErrReauthorize) {
		t.Fatalf("terminal refresh: %v", err)
	}
}

func TestDeniedAuthorizationNeverExchangesCode(t *testing.T) {
	exchanges := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			exchanges++
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := client{http: srv.Client(), authorize: srv.URL + "/authorize", token: srv.URL + "/token"}
	_, err := c.signIn(context.Background(), "host", nil, func(raw string) error {
		u, _ := url.Parse(raw)
		callback, _ := url.Parse(u.Query().Get("redirect_uri"))
		q := callback.Query()
		q.Set("state", u.Query().Get("state"))
		q.Set("error", "access_denied")
		callback.RawQuery = q.Encode()
		resp, e := srv.Client().Get(callback.String())
		if e != nil {
			return e
		}
		resp.Body.Close()
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "access_denied") || exchanges != 0 {
		t.Fatalf("denial result=%v exchanges=%d", err, exchanges)
	}
}
