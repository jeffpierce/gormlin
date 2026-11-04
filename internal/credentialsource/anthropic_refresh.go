package credentialsource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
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

func refreshAnthropicSignInFrom(ctx context.Context, path string, initial signInStore, initialData []byte, now time.Time, logger *slog.Logger, sourceID string) (string, AnthropicSignInCause, string) {
	if ctx == nil || ctx.Err() != nil || initial == nil {
		return "", AnthropicSignInCancelled, ""
	}
	unlock := lockSignInLocator(initial.Locator())
	defer unlock()
	store := initial
	data := append([]byte(nil), initialData...)
	defer clear(data)
	readStore := true
	var pending *pendingSignInWrite
	var expectedVersion [32]byte
	expectedVersionSet := false
	if pending = pendingWrite(store.Locator()); pending != nil {
		current, sameSource, mergeErr := currentPendingMerge(ctx, pending)
		var doc anthropicSignInDocument
		if mergeErr == nil {
			clear(data)
			data = current
			readStore = false
			if !sameSource {
				clearPendingWrite(store.Locator(), pending)
				pending = nil
			} else {
				expectedVersion, expectedVersionSet = pending.expected, true
				if err := store.WriteBack(ctx, current); err == nil {
					clearPendingWrite(store.Locator(), pending)
					pending = nil
					expectedVersion, expectedVersionSet = signInOAuthVersion(current)
				} else if logger != nil {
					logPendingWriteFailure(logger, store, err, 1, sourceID, anthropicAccountLogID(ctx))
				}
			}
		} else {
			// Keep the already-read source as the request input, but never write
			// while the current backing store cannot be compared.
			expectedVersion, expectedVersionSet = pending.expected, true
			readStore = false
		}
		if json.Unmarshal(data, &doc) == nil && doc.OAuth != nil && doc.OAuth.AccessToken != "" {
			if time.UnixMilli(doc.OAuth.ExpiresAt).After(now) {
				return doc.OAuth.AccessToken, "", ""
			}
		}
	}
	if readStore {
		current, err := store.Read(ctx)
		if err != nil {
			return refreshFallback(ctx, path, now, logger, sourceID, err)
		}
		clear(data)
		data = current
	}
	var existing anthropicSignInDocument
	if err := json.Unmarshal(data, &existing); err != nil {
		return "", AnthropicSignInFileUnreadable, credentialReadIncomplete
	}
	if existing.OAuth == nil || existing.OAuth.AccessToken == "" {
		return "", AnthropicSignInNoRecord, ""
	}
	if time.UnixMilli(existing.OAuth.ExpiresAt).After(now.Add(anthropicPreflightSkew)) {
		return existing.OAuth.AccessToken, "", ""
	}
	if existing.OAuth.RefreshToken == "" {
		return refreshFallback(ctx, path, now, logger, sourceID, &oauthRefreshError{code: "refresh_token_unavailable"})
	}
	updated, token, expiresAt, refreshErr := requestAnthropicRefresh(ctx, data, existing.OAuth)
	if refreshErr != nil {
		return refreshFallback(ctx, path, now, logger, sourceID, refreshErr)
	}
	if ctx.Err() != nil {
		clear(updated)
		return "", AnthropicSignInCancelled, ""
	}
	if !expectedVersionSet {
		expectedVersion, expectedVersionSet = signInOAuthVersion(data)
	}
	if writeErr := store.WriteBack(ctx, updated); writeErr != nil {
		pending := &pendingSignInWrite{store: store, data: append([]byte(nil), updated...), expected: expectedVersion, logger: logger, sourceID: sourceID, accountID: anthropicAccountLogID(ctx)}
		if setPendingWrite(store.Locator(), pending) {
			startWriteRetry(store.Locator(), pending)
		}
		if logger != nil {
			args := []any{"module", "credential", "store", store.Name(), "cause", readCause(writeErr), "attempt", 1, "refreshed_token_retained", true, "source_id", sourceID, "account_id", anthropicAccountLogID(ctx)}
			if exit, ok := credentialReadSecurityExit(writeErr); ok {
				args = append(args, "security_exit", exit)
			}
			warnTransition(logger, "signin-write:"+sourceID+":"+store.Name(), readCause(writeErr), signInWriteRetryMessage(store),
				append(args, "effect", "the refreshed Claude token is held in memory only and will be lost on restart until it is written back")...)
		}
	} else {
		if pending != nil {
			clearPendingWrite(store.Locator(), pending)
		}
		if logger != nil {
			args := []any{"module", "credential", "store", store.Name(), "source_id", sourceID, "old_expires_at", existing.OAuth.ExpiresAt, "new_expires_at", expiresAt}
			if accountID := anthropicAccountLogID(ctx); accountID != "" {
				args = append(args, "account_id", accountID)
			}
			logger.Info("claude sign-in refreshed", args...)
		}
	}
	clear(updated)
	return token, "", ""
}

func refreshFallback(ctx context.Context, path string, now time.Time, logger *slog.Logger, sourceID string, refreshErr error) (string, AnthropicSignInCause, string) {
	if ctx != nil && ctx.Err() != nil {
		return "", AnthropicSignInCancelled, ""
	}
	data, store, err := readAnthropicSignInStore(ctx, path)
	if err == nil {
		defer clear(data)
		var doc anthropicSignInDocument
		if json.Unmarshal(data, &doc) == nil && doc.OAuth != nil && doc.OAuth.AccessToken != "" &&
			time.UnixMilli(doc.OAuth.ExpiresAt).After(now) {
			if logger != nil {
				logger.Info("claude sign-in refreshed by Claude Code", "module", "credential", "store", store.Name(), "source_id", sourceID)
			}
			return doc.OAuth.AccessToken, "", ""
		}
	}
	var oauthErr *oauthRefreshError
	diagnostic := "refresh_failed"
	if errors.As(refreshErr, &oauthErr) {
		diagnostic = oauthErr.diagnostic()
	} else if err != nil {
		diagnostic = readCause(err)
	}
	if logger != nil {
		args := []any{"module", "credential", "source_id", sourceID, "cause", diagnostic}
		if accountID := anthropicAccountLogID(ctx); accountID != "" {
			args = append(args, "account_id", accountID)
		}
		warnTransition(logger, "signin-refresh:"+sourceID, diagnostic, "claude sign-in refresh failed",
			append(args, "effect", "requests through this Claude account fail until the sign-in is refreshed")...)
	}
	return "", AnthropicSignInRefreshFailed, diagnostic
}

type refreshOAuthResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ExpiresIn    int64  `json:"expires_in"`
	TokenType    string `json:"token_type"`
	Error        string `json:"error"`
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
		return nil, "", 0, &oauthRefreshError{code: "network_error"}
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
	updated, err := mergeRefreshedClaudeOAuth(original, refreshed)
	if err != nil {
		return nil, "", 0, &oauthRefreshError{status: response.StatusCode, code: "response_unusable"}
	}
	return updated, refreshed.AccessToken, time.Now().Add(time.Duration(refreshed.ExpiresIn) * time.Second).UnixMilli(), nil
}

func safeResponseError(value string) string {
	if safeOAuthCode.MatchString(value) {
		return value
	}
	return "refresh_failed"
}

func mergeRefreshedClaudeOAuth(original []byte, refreshed refreshOAuthResponse) ([]byte, error) {
	var document map[string]json.RawMessage
	if err := json.Unmarshal(original, &document); err != nil {
		return nil, err
	}
	var oauth map[string]json.RawMessage
	if raw := document["claudeAiOauth"]; len(raw) != 0 {
		if err := json.Unmarshal(raw, &oauth); err != nil {
			return nil, err
		}
	}
	if oauth == nil {
		oauth = make(map[string]json.RawMessage)
	}
	expires := time.Now().Add(time.Duration(refreshed.ExpiresIn) * time.Second).UnixMilli()
	put := func(name string, value any) error {
		data, err := json.Marshal(value)
		if err == nil {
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
		document["claudeAiOauth"] = raw
	}
	return json.Marshal(document)
}
