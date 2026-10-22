package credentialsource

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeOAuthSignInPresenceClassifiesRecordWithoutRefreshing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.json")
	cases := []struct {
		name string
		body string
		want bool
	}{
		{name: "oauth access record", body: `{"claudeAiOauth":{"accessToken":"opaque","expiresAt":1,"refreshToken":"opaque"}}`, want: true},
		{name: "API credential only", body: `{"apiKey":"opaque"}`},
		{name: "empty oauth access token", body: `{"claudeAiOauth":{"accessToken":""}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			got, store, err := ClaudeOAuthSignInPresence(context.Background(), path)
			if err != nil || got != tc.want || store != "file" {
				t.Fatalf("classification = (%v, %q, %v), want (%v, file, nil)", got, store, err, tc.want)
			}
		})
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	got, _, err := ClaudeOAuthSignInPresence(context.Background(), path)
	if err != nil || got {
		t.Fatalf("missing store = (%v, %v), want (false, nil)", got, err)
	}
	if err := os.WriteFile(path, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ClaudeOAuthSignInPresence(context.Background(), path); readCause(err) != credentialReadIncomplete {
		t.Fatalf("malformed record error cause = %q, want %q", readCause(err), credentialReadIncomplete)
	}
}
