package credentialsource

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// AnthropicSignInAccessExpiry observes the same bounded, platform-selected store
// used at dispatch. It never refreshes, retains or writes a session.
func AnthropicSignInAccessExpiry(ctx context.Context, path string) (time.Time, error) {
	data, _, err := readAnthropicSignInStore(ctx, path)
	if err != nil {
		return time.Time{}, err
	}
	defer clear(data)
	return anthropicAccessExpiry(data)
}

func anthropicAccessExpiry(data []byte) (time.Time, error) {
	var doc struct {
		OAuth *struct {
			ExpiresAt int64 `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return time.Time{}, errors.New("sign-in source is not valid JSON")
	}
	if doc.OAuth == nil || doc.OAuth.ExpiresAt <= 0 {
		return time.Time{}, errors.New("sign-in source records no OAuth expiry")
	}
	return time.UnixMilli(doc.OAuth.ExpiresAt).UTC(), nil
}
