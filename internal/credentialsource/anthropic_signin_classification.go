package credentialsource

import (
	"context"
	"encoding/json"
	"path/filepath"
)

// ClaudeOAuthSignInPresence qualifies the configured Claude Code store as an
// OAuth source candidate. It reads the store privately but returns no
// credential data and never refreshes or writes the record.
func ClaudeOAuthSignInPresence(ctx context.Context, path string) (bool, string, error) {
	if ctx == nil || ctx.Err() != nil {
		return false, "", credentialReadFailure(credentialReadIncomplete)
	}
	if path == "" || !filepath.IsAbs(path) {
		return false, "", credentialReadFailure(credentialReadIncomplete)
	}

	data, store, err := readAnthropicSignInStore(ctx, path)
	if err != nil {
		if readCause(err) == credentialReadFileMissing {
			return false, "", nil
		}
		return false, "", err
	}
	defer clear(data)

	var document anthropicSignInDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return false, store.Name(), credentialReadFailure(credentialReadIncomplete)
	}
	return document.OAuth != nil && document.OAuth.AccessToken != "", store.Name(), nil
}
