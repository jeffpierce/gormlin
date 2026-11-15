package credentialsource

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"

	"testing"
	"time"
)

func TestAnthropicRefreshUsesLocalEndpointAndPreservesCredentialDocument(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" ||
			r.Header.Get("anthropic-beta") != claudeOAuthBeta {
			t.Error("refresh request did not match the expected OAuth wire shape")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error("refresh request body could not be read")
			return
		}
		var request map[string]string
		if err := json.Unmarshal(body, &request); err != nil || request["grant_type"] != "refresh_token" || request["refresh_token"] != "fake-refresh" || request["client_id"] != claudeOAuthClientID ||
			request["scope"] != "user:profile user:inference" {
			t.Error("refresh request form was incomplete")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"fake-access-next","refresh_token":"fake-refresh-next","expires_in":3600,"scope":"user:inference user:profile"}`)
	}))
	defer server.Close()

	original := []byte(`{"topLevelFuture":true,"claudeAiOauth":{"accessToken":"fake-access","refreshToken":"fake-refresh","expiresAt":1,"scopes":["user:profile","user:inference"],"subscriptionType":"max","rateLimitTier":"default","futureOAuthField":{"kept":true}}}`)
	updated, access, expiry, err := requestAnthropicRefreshAt(context.Background(), server.URL, original, &anthropicSignInDocumentOAuth{
		RefreshToken: "fake-refresh", Scopes: []string{"user:profile", "user:inference"},
	})
	if err != nil || access != "fake-access-next" || expiry <= time.Now().UnixMilli() {
		t.Fatal("local refresh response was not accepted")
	}
	var document map[string]any
	if err := json.Unmarshal(updated, &document); err != nil {
		t.Fatal("refreshed credential document was not valid JSON")
	}
	oauth, ok := document["claudeAiOauth"].(map[string]any)
	if !ok || document["topLevelFuture"] != true || oauth["futureOAuthField"] == nil || oauth["subscriptionType"] != "max" ||
		oauth["accessToken"] != "fake-access-next" || oauth["refreshToken"] != "fake-refresh-next" || oauth["scopes"] == nil {
		t.Fatal("refresh did not preserve unknown fields and rotate only the OAuth record")
	}
}
