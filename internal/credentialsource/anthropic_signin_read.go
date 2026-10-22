package credentialsource

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"
)

// anthropicSignInDocument is the one definition of Claude's OAuth record fields.
// Refresh writes preserve unknown surrounding JSON fields as raw messages.
type anthropicSignInDocument struct {
	OAuth *anthropicSignInDocumentOAuth `json:"claudeAiOauth"`
}

type anthropicSignInDocumentOAuth struct {
	AccessToken         string   `json:"accessToken"`
	RefreshToken        string   `json:"refreshToken"`
	ExpiresAt           int64    `json:"expiresAt"`
	RefreshTokenExpires int64    `json:"refreshTokenExpiresAt"`
	Scopes              []string `json:"scopes"`
	SubscriptionType    string   `json:"subscriptionType"`
	RateLimitTier       string   `json:"rateLimitTier"`
}

// AnthropicSignInCause names why a sign-in observation produced no usable token.
// It is a cause name only: never file contents, never token material, never a
// provider message.
type AnthropicSignInCause string

const (
	AnthropicSignInCancelled      AnthropicSignInCause = "source_observation_cancelled"
	AnthropicSignInPathUnfit      AnthropicSignInCause = "signin_path_unqualified"
	AnthropicSignInFileMissing    AnthropicSignInCause = "credential_file_missing"
	AnthropicSignInFileUnreadable AnthropicSignInCause = "credential_file_unreadable"
	// AnthropicSignInUnavailable remains an alias for callers that only need the
	// broad unreadable category. New callers should retain the companion cause.
	AnthropicSignInUnavailable   AnthropicSignInCause = AnthropicSignInFileUnreadable
	AnthropicSignInNoRecord      AnthropicSignInCause = "subscription_oauth_record_unavailable"
	AnthropicSignInExpired       AnthropicSignInCause = "vendor_refresh_required"
	AnthropicSignInRefreshFailed AnthropicSignInCause = "vendor_refresh_failed"
)

// anthropicPreflightSkew is the margin a pre-flight observation demands, so a
// listing or a discovery call does not start with a token that expires mid-call.
// It matches the refresh trigger point the quarry uses
// (gormlin-app/internal/provider/anthropic/auth.go refreshBufferMs).
const anthropicPreflightSkew = 5 * time.Minute

// anthropicUseSkew is the refresh margin for request-time use.
const anthropicUseSkew = anthropicPreflightSkew

// ObserveAnthropicSignInToken returns the subscription access token for a
// pre-flight call inside the caller's own frame. If it is near expiry, the
// observer refreshes through the selected Claude Code store and writes the
// rotated OAuth record back there. It never returns or logs the file contents.
// Retry warnings carry only closed causes. The access token reaches only the
// caller that makes the qualified provider request.
func ObserveAnthropicSignInToken(ctx context.Context, path string, now time.Time) (string, AnthropicSignInCause, string) {
	return observeAnthropicSignIn(ctx, path, now, anthropicPreflightSkew)
}

// observeAnthropicSignIn is the single read of the sign-in file. skew is how much
// remaining validity the caller requires; see the two constants above.
func observeAnthropicSignIn(ctx context.Context, path string, now time.Time, skew time.Duration) (string, AnthropicSignInCause, string) {
	if ctx == nil || ctx.Err() != nil {
		return "", AnthropicSignInCancelled, ""
	}
	if path == "" || !filepath.IsAbs(path) {
		return "", AnthropicSignInPathUnfit, ""
	}
	retry := newCredentialReadRetry(time.Now())
	for {
		data, store, err := readAnthropicSignInStore(ctx, path)
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return "", AnthropicSignInCancelled, ""
			}
			cause := readCause(err)
			if cause == credentialReadFileMissing {
				return "", AnthropicSignInFileMissing, cause
			}
			return "", AnthropicSignInFileUnreadable, cause
		}
		var document anthropicSignInDocument
		parseErr := json.Unmarshal(data, &document)
		clear(data)
		if parseErr != nil {
			if ctx.Err() != nil {
				if errors.Is(ctx.Err(), context.Canceled) {
					return "", AnthropicSignInCancelled, ""
				}
				return "", AnthropicSignInFileUnreadable, credentialReadIncomplete
			}
			if retry.wait(ctx, credentialReadIncomplete, false) {
				continue
			}
			if errors.Is(ctx.Err(), context.Canceled) {
				return "", AnthropicSignInCancelled, ""
			}
			return "", AnthropicSignInFileUnreadable, credentialReadIncomplete
		}
		if document.OAuth == nil || document.OAuth.AccessToken == "" {
			return "", AnthropicSignInNoRecord, ""
		}
		logger, sourceID := credentialReadLogTarget(ctx)
		resolved, hadPending := resolvePendingForRead(ctx, store, data, logger, sourceID, anthropicAccountLogID(ctx))
		if hadPending {
			clear(data)
			data = resolved
			if parseErr = json.Unmarshal(data, &document); parseErr != nil || document.OAuth == nil || document.OAuth.AccessToken == "" {
				clear(data)
				return "", AnthropicSignInFileUnreadable, credentialReadIncomplete
			}
		}
		if !time.UnixMilli(document.OAuth.ExpiresAt).UTC().After(now.Add(skew)) {
			logger, sourceID := credentialReadLogTarget(ctx)
			token, cause, detail := refreshAnthropicSignInFrom(ctx, path, store, data, now, logger, sourceID)
			clear(data)
			return token, cause, detail
		}
		if ctx.Err() != nil {
			clear(data)
			return "", AnthropicSignInCancelled, ""
		}
		token := document.OAuth.AccessToken
		clear(data)
		return token, "", ""
	}
}

func logAnthropicSignInRead(ctx context.Context, store string, started time.Time, data []byte) {
	logger, sourceID := credentialReadLogTarget(ctx)
	args := []any{"module", "credential", "store", store, "bytes", len(data),
		"elapsed_ms", time.Since(started).Milliseconds(), "source_id", sourceID}
	if store == "keychain" {
		args = append(args, "service_suffix", "default")
	}
	logger.Debug("claude sign-in read", args...)
}

// anthropicSignInFileState reports the observed state of the sign-in file for a
// log line: present, missing, unreadable with cause, no_record, expired or cancelled. The token it reads is
// discarded here and never leaves this frame.
func anthropicSignInFileState(ctx context.Context, path string, now time.Time) string {
	_, cause, readCause := observeAnthropicSignIn(ctx, path, now, anthropicUseSkew)
	switch cause {
	case "":
		return "present"
	case AnthropicSignInFileMissing:
		return "missing"
	case AnthropicSignInFileUnreadable:
		return "unreadable:" + readCause
	case AnthropicSignInExpired:
		return "expired"
	case AnthropicSignInCancelled:
		return "cancelled"
	case AnthropicSignInNoRecord:
		return "no_record"
	case AnthropicSignInRefreshFailed:
		return "refresh_failed:" + readCause
	default:
		return "unreadable:" + string(cause)
	}
}
