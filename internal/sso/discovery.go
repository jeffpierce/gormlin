package sso

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	maxDocumentBytes = 1 << 20
	discoveryTTL     = time.Hour
)

// provider is the discovery document fields this package uses, checked.
type provider struct {
	issuer        string
	authorization string // authorization_endpoint
	token         string // token_endpoint
	jwksURI       string
	fetched       time.Time
}

type discoveryDocument struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	JWKSURI               string   `json:"jwks_uri"`
	ResponseTypes         []string `json:"response_types_supported"`
	SigningAlgs           []string `json:"id_token_signing_alg_values_supported"`
	ChallengeMethods      []string `json:"code_challenge_methods_supported"`
}

// discoveryURL is <issuer>/.well-known/openid-configuration (OIDC Discovery 4).
func discoveryURL(issuer string) string {
	return strings.TrimSuffix(issuer, "/") + "/.well-known/openid-configuration"
}

// discover fetches and checks the provider's discovery document. The issuer it
// states must equal the configured issuer exactly (OIDC Discovery 4.3).
func discover(ctx context.Context, client *http.Client, issuer string, now time.Time) (provider, error) {
	var doc discoveryDocument
	if err := getJSON(ctx, client, discoveryURL(issuer), &doc); err != nil {
		return provider{}, fmt.Errorf("discovery: %w", err)
	}
	if doc.Issuer != issuer {
		return provider{}, fmt.Errorf("discovery: the provider states issuer %q, which does not equal the configured issuer %q; set the issuer exactly as the provider states it", doc.Issuer, issuer)
	}
	for name, endpoint := range map[string]string{"authorization_endpoint": doc.AuthorizationEndpoint, "token_endpoint": doc.TokenEndpoint, "jwks_uri": doc.JWKSURI} {
		if _, err := OriginOf(endpoint); err != nil {
			return provider{}, fmt.Errorf("discovery: %s %q is not an https URL: %v", name, endpoint, err)
		}
	}
	if len(doc.ResponseTypes) > 0 && !containsString(doc.ResponseTypes, "code") {
		return provider{}, fmt.Errorf("discovery: the provider does not support the authorization code flow")
	}
	if len(doc.SigningAlgs) > 0 && !containsString(doc.SigningAlgs, "RS256") {
		return provider{}, fmt.Errorf("discovery: the provider does not sign ID tokens with RS256")
	}
	if len(doc.ChallengeMethods) > 0 && !containsString(doc.ChallengeMethods, "S256") {
		return provider{}, fmt.Errorf("discovery: the provider does not support PKCE S256")
	}
	return provider{issuer: doc.Issuer, authorization: doc.AuthorizationEndpoint, token: doc.TokenEndpoint, jwksURI: doc.JWKSURI, fetched: now}, nil
}

// getJSON fetches a bounded JSON document. Errors name the status and URL;
// these URLs are public provider metadata, never credentials.
func getJSON(ctx context.Context, client *http.Client, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDocumentBytes+1))
	if err != nil {
		return fmt.Errorf("GET %s: read: %w", url, err)
	}
	if len(body) > maxDocumentBytes {
		return fmt.Errorf("GET %s: document is larger than %d bytes", url, maxDocumentBytes)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("GET %s: not JSON: %w", url, err)
	}
	return nil
}
