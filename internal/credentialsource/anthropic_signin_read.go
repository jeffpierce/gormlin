package credentialsource

import (
	"context"
	"encoding/json"

	"log/slog"
	"path/filepath"
	"time"
)

// anthropicSignInDocument is the one definition of Claude's OAuth record fields.
// Private refresh merges preserve unknown surrounding JSON fields.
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
// It matches the refresh trigger point the earlier implementation uses
// (its refreshBufferMs).
const anthropicPreflightSkew = 5 * time.Minute

// anthropicUseSkew is the refresh margin for request-time use.
const anthropicUseSkew = anthropicPreflightSkew

// ObserveAnthropicSignInToken returns the subscription access token for a
// pre-flight call inside the caller's own frame. If it is near expiry, the
// observer uses only a still-valid external token unless its request has an
// explicit session owner. Production discovery uses ObserveDiscoveredClaudeSession;
// enrolled handles supply their exact account owner. No vendor store is written.
func ObserveAnthropicSignInToken(ctx context.Context, path string, now time.Time) (string, AnthropicSignInCause, string) {
	return observeAnthropicSignIn(ctx, path, now, anthropicPreflightSkew)
}

// ObserveDiscoveredClaudeSession refreshes a host-derived discovery source using
// the same profile's session authority. It does not invent an enrolled account.
func ObserveDiscoveredClaudeSession(ctx context.Context, path string, now time.Time, sessions OAuthSessionOwner, logger *slog.Logger) (string, AnthropicSignInCause, string) {
	const sourceID = "file:anthropic:claude-signin"
	ctx = withCredentialReadLogContext(ctx, logger, sourceID)
	ctx = withOAuthRetention(ctx, sessions, sourceID, "", true)
	return observeAnthropicSignIn(ctx, path, now, anthropicPreflightSkew)
}

// observeAnthropicSignIn observes the external selection at use, then resolves
// its current Gormlin-owned refresh lineage without writing the vendor store.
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
			if ctx.Err() != nil {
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
		if parseErr != nil {
			clear(data)
			if retry.wait(ctx, credentialReadIncomplete, false) {
				continue
			}
			if ctx.Err() != nil {
				return "", AnthropicSignInCancelled, ""
			}
			return "", AnthropicSignInFileUnreadable, credentialReadIncomplete
		}
		if document.OAuth == nil || document.OAuth.AccessToken == "" {
			clear(data)
			return retainedClaudeSession(ctx, store, now, skew, requestAnthropicRefresh)
		}
		token, cause, detail := resolveClaudeSession(ctx, path, store, data, now, skew)
		clear(data)
		if ctx.Err() != nil {
			return "", AnthropicSignInCancelled, ""
		}
		if cause == claudeSourceChanged {
			continue
		}
		return token, cause, detail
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
