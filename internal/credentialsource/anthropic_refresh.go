package credentialsource

import (
	"bytes"
	"context"
	"encoding/json"

	"io"

	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	claudeOAuthRefreshURL = "https://platform.claude.com/v1/oauth/token"
	claudeOAuthClientID   = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	claudeOAuthBeta       = "oauth-2025-04-20"
)

var safeOAuthCode = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var safeOAuthDiagnostic = regexp.MustCompile(`^[1-5][0-9]{2} [a-zA-Z0-9_-]{1,64}$`)

type oauthRefreshError struct {
	status int
	code   string
}

func (e *oauthRefreshError) Error() string { return "Claude OAuth refresh failed" }
func (e *oauthRefreshError) diagnostic() string {
	if e == nil {
		return "refresh_failed"
	}
	code := e.code
	if !safeOAuthCode.MatchString(code) {
		code = "refresh_failed"
	}
	if e.status < 100 || e.status > 599 {
		return code
	}
	return strconv.Itoa(e.status) + " " + code
}

type refreshOAuthResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ExpiresIn    int64  `json:"expires_in"`
	TokenType    string `json:"token_type"`
	Error        string `json:"error"`
	expiresAt    int64
}

func requestAnthropicRefresh(ctx context.Context, original []byte, oauth *anthropicSignInDocumentOAuth) ([]byte, string, int64, error) {
	return requestAnthropicRefreshAt(ctx, claudeOAuthRefreshURL, original, oauth)
}

func requestAnthropicRefreshAt(ctx context.Context, endpoint string, original []byte, oauth *anthropicSignInDocumentOAuth) ([]byte, string, int64, error) {
	payload := map[string]string{
		"grant_type": "refresh_token", "refresh_token": oauth.RefreshToken, "client_id": claudeOAuthClientID,
	}
	if len(oauth.Scopes) > 0 {
		payload["scope"] = strings.Join(oauth.Scopes, " ")
	}
	requestBody, err := json.Marshal(payload)
	if err != nil {
		return nil, "", 0, &oauthRefreshError{code: "request_failed"}
	}
	defer clear(requestBody)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(requestBody))
	if err != nil {
		return nil, "", 0, &oauthRefreshError{code: "request_failed"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("anthropic-beta", claudeOAuthBeta)
	response, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, "", 0, &oauthRefreshError{code: "refresh_outcome_unconfirmed"}
	}
	defer response.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxCredentialFileBytes+1))
	if readErr != nil || int64(len(body)) > maxCredentialFileBytes {
		clear(body)
		return nil, "", 0, &oauthRefreshError{status: response.StatusCode, code: "response_unreadable"}
	}
	defer clear(body)
	var refreshed refreshOAuthResponse
	if json.Unmarshal(body, &refreshed) != nil || response.StatusCode < 200 || response.StatusCode >= 300 ||
		refreshed.AccessToken == "" || refreshed.ExpiresIn <= 0 {
		return nil, "", 0, &oauthRefreshError{status: response.StatusCode, code: safeResponseError(refreshed.Error)}
	}
	// Compute once so returned metadata and retained payload name one result.
	if refreshed.ExpiresIn > int64((1<<63-1)/int64(time.Second)) {
		return nil, "", 0, &oauthRefreshError{status: response.StatusCode, code: "response_unusable"}
	}
	refreshed.expiresAt = time.Now().Add(time.Duration(refreshed.ExpiresIn) * time.Second).UnixMilli()
	updated, err := mergeRefreshedClaudeOAuth(original, refreshed)
	if err != nil {
		return nil, "", 0, &oauthRefreshError{status: response.StatusCode, code: "response_unusable"}
	}
	return updated, refreshed.AccessToken, refreshed.expiresAt, nil
}

func safeResponseError(value string) string {
	if safeOAuthCode.MatchString(value) {
		return value
	}
	return "refresh_failed"
}

func mergeRefreshedClaudeOAuth(original []byte, refreshed refreshOAuthResponse) ([]byte, error) {
	var document map[string]json.RawMessage
	defer func() { clearRawClaudeFields(document) }()
	if err := json.Unmarshal(original, &document); err != nil {
		return nil, err
	}
	var oauth map[string]json.RawMessage
	defer func() { clearRawClaudeFields(oauth) }()
	if raw := document["claudeAiOauth"]; len(raw) != 0 {
		if err := json.Unmarshal(raw, &oauth); err != nil {
			return nil, err
		}
	}
	if oauth == nil {
		oauth = make(map[string]json.RawMessage)
	}
	expires := refreshed.expiresAt
	if expires == 0 {
		expires = time.Now().Add(time.Duration(refreshed.ExpiresIn) * time.Second).UnixMilli()
	}
	put := func(name string, value any) error {
		data, err := json.Marshal(value)
		if err == nil {
			clear(oauth[name])
			oauth[name] = data
		}
		return err
	}
	fields := map[string]any{"accessToken": refreshed.AccessToken, "expiresAt": expires}
	if refreshed.RefreshToken != "" {
		fields["refreshToken"] = refreshed.RefreshToken
	}
	for key, value := range fields {
		if err := put(key, value); err != nil {
			return nil, err
		}
	}
	if raw, err := json.Marshal(oauth); err != nil {
		return nil, err
	} else {
		clear(document["claudeAiOauth"])
		document["claudeAiOauth"] = raw
	}
	return json.Marshal(document)
}
