package credentialsource

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

const claudeSourceChanged AnthropicSignInCause = "external_source_changed"

// resolveClaudeSession re-observes the selected external store under the local
// refresh lock. Vendor storage is discovery-only: neither rename nor security
// -U supplies conditional replacement against independent Claude Code writers.
func resolveClaudeSession(ctx context.Context, path string, store signInStore, observed []byte, now time.Time, skew time.Duration) (string, AnthropicSignInCause, string) {
	return resolveClaudeSessionUsing(ctx, path, store, observed, now, skew, requestAnthropicRefresh)
}

type claudeRefresher func(context.Context, []byte, *anthropicSignInDocumentOAuth) ([]byte, string, int64, error)

func resolveClaudeSessionUsing(ctx context.Context, path string, store signInStore, observed []byte, now time.Time, skew time.Duration, refresh claudeRefresher) (string, AnthropicSignInCause, string) {
	unlock := lockSignInLocator(store.Locator())
	defer unlock()
	if ctx.Err() != nil {
		return "", AnthropicSignInCancelled, ""
	}
	data, err := store.Read(ctx)
	if err != nil {
		return claudeObservedFallback(ctx, store, observed, now, err)
	}
	defer clear(data)
	baseline, valid := signInOAuthVersion(data)
	if !valid {
		var shape anthropicSignInDocument
		if json.Unmarshal(data, &shape) != nil {
			return "", AnthropicSignInFileUnreadable, credentialReadIncomplete
		}
		return "", AnthropicSignInNoRecord, ""
	}
	target := oauthTarget(ctx, store)
	logger, sourceID := credentialReadLogTarget(ctx)
	noteRecovered(logger, "signin-reread:"+sourceID, "Claude selected store can be re-read", "module", "credential", "source_id", sourceID)
	current := data
	if target.store != nil {
		retained, loadErr := target.store.Load(target.coordinate, baseline)
		defer clear(retained)
		if loadErr != nil {
			warnTransition(logger, "signin-retention-read:"+sourceID, "retention_unreadable", "Claude retained session could not be read",
				"module", "credential", "source_id", sourceID, "effect", "using a still-valid external token when available; not refreshing potentially superseded material")
			if token := validClaudeToken(data, now); token != "" {
				return token, "", ""
			}
			return "", AnthropicSignInFileUnreadable, credentialReadPlatformUnavailable
		}
		noteRecovered(logger, "signin-retention-read:"+sourceID, "Claude retained session is readable again", "module", "credential", "source_id", sourceID)
		if len(retained) > 0 {
			merged, mergeErr := mergeOwnedClaudeDocument(data, retained)
			if mergeErr != nil {
				return "", AnthropicSignInFileUnreadable, credentialReadIncomplete
			}
			defer clear(merged)
			current = merged
		} else {
			noteRecovered(logger, "signin-sync:"+sourceID, "Claude external sign-in selected", "module", "credential", "source_id", sourceID)
		}
	}
	var existing anthropicSignInDocument
	if json.Unmarshal(current, &existing) != nil || existing.OAuth == nil {
		return "", AnthropicSignInFileUnreadable, credentialReadIncomplete
	}
	if time.UnixMilli(existing.OAuth.ExpiresAt).After(now.Add(skew)) {
		noteRecovered(logger, "signin-refresh:"+sourceID, "Claude session is usable again", "module", "credential", "source_id", sourceID)
		return existing.OAuth.AccessToken, "", ""
	}
	if target.store == nil {
		if token := validClaudeToken(current, now); token != "" {
			return token, "", ""
		}
		return "", AnthropicSignInRefreshFailed, "retention_owner_unavailable"
	}
	if existing.OAuth.RefreshToken == "" {
		return claudeRefreshFallback(ctx, path, current, baseline, now, &oauthRefreshError{code: "refresh_token_unavailable"})
	}
	updated, token, _, refreshErr := refresh(ctx, current, existing.OAuth)
	if refreshErr != nil {
		return claudeRefreshFallback(ctx, path, current, baseline, now, refreshErr)
	}
	defer clear(updated)
	// Transfer before checking cancellation. Retain copies before I/O and owns
	// retry independently of the inference or model-list request.
	_ = target.store.Retain(target.coordinate, baseline, updated)
	noteRecovered(logger, "signin-refresh:"+sourceID, "Claude session refresh recovered", "module", "credential", "source_id", sourceID)
	logger.Info("Claude refreshed session retained by Gormlin", "module", "credential", "source_id", sourceID, "account_id", target.coordinate.AccountID, "external_store_written", false)
	warnTransition(logger, "signin-sync:"+sourceID, "separate_session_view", "Claude Code and Gormlin now have separate local refresh state",
		"module", "credential", "source_id", sourceID, "account_id", target.coordinate.AccountID, "effect", "Gormlin leaves Claude Code credentials unchanged; provider rotation may require a fresh Claude Code sign-in, which Gormlin adopts on its next use")
	if ctx.Err() != nil {
		return "", AnthropicSignInCancelled, ""
	}
	fresh, readErr := store.Read(ctx)
	defer clear(fresh)
	if readErr != nil {
		return "", AnthropicSignInFileUnreadable, readCause(readErr)
	}
	newBaseline, ok := signInOAuthVersion(fresh)
	if !ok {
		var shape anthropicSignInDocument
		if json.Unmarshal(fresh, &shape) != nil {
			return "", AnthropicSignInFileUnreadable, credentialReadIncomplete
		}
		return "", AnthropicSignInNoRecord, ""
	}
	if newBaseline != baseline {
		noteRecovered(logger, "signin-sync:"+sourceID, "Claude external sign-in changed; selecting it on the next observation", "module", "credential", "source_id", sourceID)
		return "", claudeSourceChanged, ""
	}
	return token, "", ""
}

func validClaudeToken(data []byte, now time.Time) string {
	var d anthropicSignInDocument
	if json.Unmarshal(data, &d) == nil && d.OAuth != nil && time.UnixMilli(d.OAuth.ExpiresAt).After(now) {
		return d.OAuth.AccessToken
	}
	return ""
}

func claudeRefreshFallback(ctx context.Context, path string, prior []byte, baseline [32]byte, now time.Time, refreshErr error) (string, AnthropicSignInCause, string) {
	logger, sourceID := credentialReadLogTarget(ctx)
	diagnostic := "refresh_failed"
	var oauthErr *oauthRefreshError
	if errors.As(refreshErr, &oauthErr) {
		diagnostic = oauthErr.diagnostic()
	}
	if ctx.Err() != nil {
		if diagnostic == "refresh_outcome_unconfirmed" || (oauthErr != nil && oauthErr.code == "response_unreadable") {
			logger.Warn("Claude refresh result was not received before cancellation", "module", "credential", "source_id", sourceID, "cause", diagnostic, "effect", "provider rotation is unconfirmed; the next request re-observes Claude Code and retained session state")
		}
		return "", AnthropicSignInCancelled, ""
	}
	warnTransition(logger, "signin-refresh:"+sourceID, diagnostic, "Claude session refresh failed",
		"module", "credential", "source_id", sourceID, "cause", diagnostic, "effect", "trying usable retained or external credentials; a lost response may have changed provider refresh state")
	data, _, readErr := readAnthropicSignInStore(ctx, path)
	defer clear(data)
	if readErr == nil {
		after, ok := signInOAuthVersion(data)
		if ok && after != baseline {
			return "", claudeSourceChanged, ""
		}
		if ok && after == baseline {
			if token := validClaudeToken(prior, now); token != "" {
				return token, "", ""
			}
			if token := validClaudeToken(data, now); token != "" {
				return token, "", ""
			}
		}
	} else {
		if ctx.Err() != nil {
			return "", AnthropicSignInCancelled, ""
		}
		// prior was successfully selected against this call's external
		// snapshot before refresh. A failed reread is not a replacement
		// observation and must not discard that still-valid fallback.
		token := validClaudeToken(prior, now)
		warnTransition(logger, "signin-reread:"+sourceID, readCause(readErr), "Claude store re-read failed after refresh failure",
			"module", "credential", "source_id", sourceID, "refresh_cause", diagnostic, "read_cause", readCause(readErr), "same_call_fallback_usable", token != "",
			"effect", "only a still-valid session already matched to this request's successful external snapshot may be used; no cached account selection is certified")
		if token != "" {
			return token, "", ""
		}
	}
	return "", AnthropicSignInRefreshFailed, diagnostic
}
