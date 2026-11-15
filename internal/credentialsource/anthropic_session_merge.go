package credentialsource

import (
	"encoding/json"
	"errors"
)

// Merge only our owned refreshed tuple into the freshly observed external
// metadata for this request. The resulting private buffer never goes back to
// the vendor store; unknown fields and externally updated scopes remain current.
func mergeOwnedClaudeDocument(current, retained []byte) ([]byte, error) {
	var external, owned map[string]json.RawMessage
	var externalOAuth, ownedOAuth map[string]json.RawMessage
	defer func() {
		clearRawClaudeFields(external)
		clearRawClaudeFields(owned)
		clearRawClaudeFields(externalOAuth)
		clearRawClaudeFields(ownedOAuth)
	}()
	if json.Unmarshal(current, &external) != nil || json.Unmarshal(retained, &owned) != nil ||
		json.Unmarshal(external["claudeAiOauth"], &externalOAuth) != nil || json.Unmarshal(owned["claudeAiOauth"], &ownedOAuth) != nil || externalOAuth == nil || ownedOAuth == nil {
		return nil, errors.New("Claude session metadata is unreadable")
	}
	for _, key := range []string{"accessToken", "refreshToken", "expiresAt"} {
		if value := ownedOAuth[key]; len(value) > 0 {
			clear(externalOAuth[key])
			externalOAuth[key] = value
		}
	}
	oauth, err := json.Marshal(externalOAuth)
	if err != nil {
		return nil, err
	}
	defer clear(oauth)
	clear(external["claudeAiOauth"])
	external["claudeAiOauth"] = oauth
	return json.Marshal(external)
}

func clearRawClaudeFields(fields map[string]json.RawMessage) {
	for _, value := range fields {
		clear(value)
	}
}
