package credentialsource

import (
	"context"
	"time"
)

// A successful snapshot from THIS call remains usable when a second read is
// transiently unavailable. This does not certify any cached account selection:
// the initial read must have succeeded, and this branch never refreshes.
func claudeObservedFallback(ctx context.Context, store signInStore, observed []byte, now time.Time, readErr error) (string, AnthropicSignInCause, string) {
	if ctx.Err() != nil {
		return "", AnthropicSignInCancelled, ""
	}
	logger, sourceID := credentialReadLogTarget(ctx)
	warnTransition(logger, "signin-reread:"+sourceID, readCause(readErr), "Claude store re-read unavailable",
		"module", "credential", "source_id", sourceID, "cause", readCause(readErr), "effect", "using only a still-valid session matched to the successful external snapshot from this request; no refresh attempted")
	target := oauthTarget(ctx, store)
	if baseline, valid := signInOAuthVersion(observed); valid && target.store != nil {
		retained, err := target.store.Load(target.coordinate, baseline)
		defer clear(retained)
		if err == nil {
			if token := validClaudeToken(retained, now); token != "" {
				return token, "", ""
			}
		}
	}
	if token := validClaudeToken(observed, now); token != "" {
		return token, "", ""
	}
	return "", AnthropicSignInFileUnreadable, readCause(readErr)
}
