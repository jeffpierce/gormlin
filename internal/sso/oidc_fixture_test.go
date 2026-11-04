package sso

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeIdP is a local OIDC provider shaped like Entra's v2.0 endpoints:
// discovery, JWKS, authorize (code + PKCE S256) and token. Not a witness.
type fakeIdP struct {
	t        *testing.T
	srv      *httptest.Server
	key      *rsa.PrivateKey
	kid      string
	issuer   string
	clientID string
	now      func() time.Time

	mu          sync.Mutex
	roles       []string
	codes       map[string]grant
	refresh     map[string]grant
	jwksFetches int
	tokenStatus int  // non-zero: the token endpoint fails with this status
	keycloak    bool // claims shaped like Keycloak 26's: no oid or tid
}

type grant struct{ nonce, challenge, redirect, sub string }

var testKeys sync.Map // bits -> *rsa.PrivateKey, generated once per run

func testKey(t *testing.T, name string) *rsa.PrivateKey {
	if k, ok := testKeys.Load(name); ok {
		return k.(*rsa.PrivateKey)
	}
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	actual, _ := testKeys.LoadOrStore(name, k)
	return actual.(*rsa.PrivateKey)
}

func newFakeIdP(t *testing.T) *fakeIdP {
	f := &fakeIdP{t: t, key: testKey(t, "primary"), kid: "kid-1", clientID: "00000000-test-client", now: time.Now,
		roles: []string{"Reader"}, codes: map[string]grant{}, refresh: map[string]grant{}}
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	f.issuer = f.srv.URL + "/tenant-zz/v2.0"
	mux.HandleFunc("/tenant-zz/v2.0/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": f.issuer, "authorization_endpoint": f.srv.URL + "/authorize",
			"token_endpoint": f.srv.URL + "/token", "jwks_uri": f.srv.URL + "/keys", "response_types_supported": []string{"code", "id_token"},
			"id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		f.jwksFetches++
		key, kid := f.key, f.kid
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "use": "sig", "kid": kid,
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
	})
	mux.HandleFunc("/authorize", f.authorize)
	mux.HandleFunc("/token", f.token)
	return f
}

func (f *fakeIdP) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect := q.Get("redirect_uri")
	if q.Get("client_id") != f.clientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		q.Get("scope") != Scopes || !strings.HasPrefix(redirect, "http://127.0.0.1:") || !strings.HasSuffix(redirect, CallbackPath) {
		http.Error(w, "bad authorize request", http.StatusBadRequest)
		return
	}
	code := randomToken()
	f.mu.Lock()
	f.codes[code] = grant{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: redirect, sub: "sub-zz-1"}
	f.mu.Unlock()
	http.Redirect(w, r, redirect+"?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
}

func (f *fakeIdP) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tokenStatus != 0 {
		w.WriteHeader(f.tokenStatus)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"AADSTS70008: ZZPSEUDO7731 expired. Trace ID: x"}`))
		return
	}
	var g grant
	switch r.Form.Get("grant_type") {
	case "authorization_code":
		c, ok := f.codes[r.Form.Get("code")]
		delete(f.codes, r.Form.Get("code"))
		if !ok || c.redirect != r.Form.Get("redirect_uri") || challengeS256(r.Form.Get("code_verifier")) != c.challenge || r.Form.Get("client_id") != f.clientID {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		g = c
	case "refresh_token":
		c, ok := f.refresh[r.Form.Get("refresh_token")]
		delete(f.refresh, r.Form.Get("refresh_token"))
		if !ok {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		g = c
		g.nonce = "" // Entra omits nonce from a refreshed ID token
	default:
		http.Error(w, `{"error":"unsupported_grant_type"}`, http.StatusBadRequest)
		return
	}
	rt := "zzrefresh-" + randomToken()
	f.refresh[rt] = grant{nonce: "", sub: g.sub}
	claims := f.claims(g.sub, g.nonce)
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "zzaccess-" + randomToken(), "token_type": "Bearer", "expires_in": 3600,
		"refresh_token": rt, "id_token": signJWT(f.t, f.key, map[string]any{"alg": "RS256", "kid": f.kid, "typ": "JWT"}, claims)})
}

func (f *fakeIdP) claims(sub, nonce string) map[string]any {
	now := f.now()
	c := map[string]any{"iss": f.issuer, "aud": f.clientID, "sub": sub, "name": "ZZPSEUDO7731 Name",
		"preferred_username": "zzpseudo7731@example.test", "iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Hour).Unix()}
	if f.keycloak {
		// Keycloak 26's ID token: no oid or tid, azp and typ ID, and no roles
		// claim at all for a user with no roles.
		c["azp"], c["typ"], c["sid"], c["acr"], c["email_verified"] = f.clientID, "ID", "sid-zz", "1", true
	} else {
		c["oid"], c["tid"] = "oid-zz-1", "tid-zz-1"
	}
	if f.roles != nil {
		c["roles"] = f.roles
	}
	if nonce != "" {
		c["nonce"] = nonce
	}
	return c
}

// wantSubject is the subject= value receipts must carry for this provider,
// computed here rather than by subjectRef.
func (f *fakeIdP) wantSubject() string {
	if f.keycloak {
		return hashRef("sub:sub-zz-1")
	}
	return hashRef("oid-zz-1")
}

func hashRef(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

func (f *fakeIdP) policy(t *testing.T, reach ...ReachRule) Policy {
	p, err := ParseSettings(Settings{SSO: SSOSettings{Issuer: f.issuer, ClientID: f.clientID}, Reach: reach})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func signJWT(t *testing.T, key *rsa.PrivateKey, header, claims map[string]any) string {
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// memorySection is a settings.json stand-in for one section.
type memorySection struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (m *memorySection) Read(section string, v any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.data[section]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, v)
}

func (m *memorySection) Write(section string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = map[string][]byte{}
	}
	m.data[section] = raw
	return nil
}

// memoryVault stands in for internal/sealedfile.
type memoryVault struct {
	mu    sync.Mutex
	plain []byte
}

func (v *memoryVault) Read() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.plain == nil {
		return nil, fmt.Errorf("sealed file: %w", os.ErrNotExist)
	}
	return append([]byte(nil), v.plain...), nil
}

func (v *memoryVault) Write(p []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.plain = append([]byte(nil), p...)
	return nil
}

func (v *memoryVault) Remove() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.plain = nil
	return nil
}
