package credentialsource

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestAnthropicExpiryUsesSelectedBoundedStoreWithoutRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.json")
	const body = `{"claudeAiOauth":{"accessToken":"fixture","refreshToken":"fixture","expiresAt":1234000}}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	expiry, err := AnthropicSignInAccessExpiry(context.Background(), path)
	if err != nil || expiry.UnixMilli() != 1234000 {
		t.Fatalf("expiry observation failed: %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != body {
		t.Fatal("expiry observation modified source")
	}
	if _, err := anthropicAccessExpiry([]byte(`{"claudeAiOauth":{"expiresAt":0}}`)); err == nil {
		t.Fatal("missing expiry accepted")
	}
}
