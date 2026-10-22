// OAuth load, refresh, and persistence are ported from the read-only quarry
// ../gormlin-app/internal/provider/anthropic/auth.go, revision
// db473fe6225d9a91db429be4e9971df576db17d7: token decoding and file load
// (24-44, 148-161), refresh request (163-234), and merged atomic temp-file
// replacement (237-300). The subscription HTTP header shape is ported from
// ../gormlin-app/internal/provider/anthropic/client.go 270-316: Bearer
// Authorization and anthropic-beta=oauth-2025-04-20. The clean-room resolver
// persists before exposing a refreshed handle and never uses an API-key lane.

package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type credentials struct {
	ClaudeAiOauth *oauthTokenSet `json:"claudeAiOauth,omitempty"`
}

type oauthTokenSet struct {
	AccessToken      string   `json:"accessToken"`
	RefreshToken     string   `json:"refreshToken"`
	ExpiresAt        int64    `json:"expiresAt"`
	Scopes           []string `json:"scopes,omitempty"`
	SubscriptionType string   `json:"subscriptionType,omitempty"`
	RateLimitTier    string   `json:"rateLimitTier,omitempty"`
}

type tokenRefreshResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ExpiresIn    int    `json:"expires_in"`
}

func (r *Resolver) loadCredentials() (credentials, error) {
	data, err := os.ReadFile(r.credPath)
	if err != nil {
		return credentials{}, err
	}
	var creds credentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return credentials{}, fmt.Errorf("parse credentials file %s: %w", r.credPath, err)
	}
	return creds, nil
}

func (r *Resolver) refreshToken(ctx context.Context, tok *oauthTokenSet) (*oauthTokenSet, error) {
	payload := map[string]any{
		"grant_type":    "refresh_token",
		"refresh_token": tok.RefreshToken,
		"client_id":     defaultOAuthClientID,
	}
	if len(tok.Scopes) > 0 {
		payload["scope"] = strings.Join(tok.Scopes, " ")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal refresh request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.tokenURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build refresh request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-beta", oauthBeta)
	resp, err := r.client.Do(req)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, fmt.Errorf("refresh request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &refreshStatusError{status: resp.StatusCode}
	}
	var result tokenRefreshResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode refresh response: %w", err)
	}
	if result.AccessToken == "" || result.ExpiresIn <= 0 {
		return nil, fmt.Errorf("refresh response has no usable token lifetime")
	}
	refreshed := &oauthTokenSet{
		AccessToken:      result.AccessToken,
		RefreshToken:     tok.RefreshToken,
		ExpiresAt:        r.now().UnixMilli() + int64(result.ExpiresIn)*1000,
		Scopes:           append([]string(nil), tok.Scopes...),
		SubscriptionType: tok.SubscriptionType,
		RateLimitTier:    tok.RateLimitTier,
	}
	if result.RefreshToken != "" {
		refreshed.RefreshToken = result.RefreshToken
	}
	return refreshed, nil
}

type refreshStatusError struct{ status int }

func (e *refreshStatusError) Error() string { return fmt.Sprintf("refresh returned HTTP %d", e.status) }

func (r *Resolver) saveCredentials(tok *oauthTokenSet) error {
	existing := make(map[string]json.RawMessage)
	data, err := os.ReadFile(r.credPath)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &existing); err != nil {
			return fmt.Errorf("existing credentials file %s is not valid JSON: %w", r.credPath, err)
		}
	case os.IsNotExist(err):
	default:
		return fmt.Errorf("read existing credentials file %s: %w", r.credPath, err)
	}
	oauthBytes, err := json.Marshal(tok)
	if err != nil {
		return fmt.Errorf("marshal OAuth record: %w", err)
	}
	existing["claudeAiOauth"] = oauthBytes
	out, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal credentials: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(r.credPath), ".credentials-*.json.tmp")
	if err != nil {
		return fmt.Errorf("create credentials temp file: %w", err)
	}
	tmpName := tmp.Name()
	removeTemp := true
	defer func() {
		if removeTemp {
			_ = os.Remove(tmpName)
		}
	}()
	n, err := tmp.Write(out)
	if err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write credentials temp file: %w", err)
	}
	if n != len(out) {
		_ = tmp.Close()
		return fmt.Errorf("write credentials temp file: %w", io.ErrShortWrite)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close credentials temp file: %w", err)
	}
	if err := os.Rename(tmpName, r.credPath); err != nil {
		return fmt.Errorf("rename credentials temp file: %w", err)
	}
	removeTemp = false
	return nil
}

type oauthHandle struct {
	reference  seam.CredentialReferenceID
	token      string
	generation int64
}

var _ seam.HTTPCredentialHandle = (*oauthHandle)(nil)

func newHandle(reference seam.CredentialReferenceID, generation int64, tok *oauthTokenSet) seam.HTTPCredentialHandle {
	return &oauthHandle{reference: reference, token: tok.AccessToken, generation: generation}
}

func (h *oauthHandle) ReferenceID() seam.CredentialReferenceID { return h.reference }

func (h *oauthHandle) Generation() int64 { return h.generation }

func (h *oauthHandle) AuthClass() seam.AuthClass { return seam.AuthClassSubscriptionOAuth }

// Apply sets only the subscription OAuth headers. The provider adapter owns
// ordinary request headers such as content type and anthropic-version.
func (h *oauthHandle) Apply(req *http.Request) error {
	if req == nil {
		return fmt.Errorf("anthropic credential apply: request is nil")
	}
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("anthropic-beta", oauthBeta)
	return nil
}
