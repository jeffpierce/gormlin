package mcpclient

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHTTPAuthenticationFailuresHaveOperatorFacingStatus(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(code)
				_, _ = w.Write([]byte("denied"))
			}))
			defer server.Close()

			manager := NewManager(context.Background(), nil, nil)
			defer manager.Close()
			config := seam.MCPServerConfig{Name: "auth-fixture", Enabled: true, Transport: "streamable-http", URL: server.URL}
			if err := manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{config}, 1); err == nil {
				t.Fatal("ApplyConfig succeeded against an authentication failure")
			}
			states, err := manager.Status(context.Background())
			if err != nil {
				t.Fatalf("Status: %v", err)
			}
			if len(states) != 1 || states[0].State != "auth_required" || states[0].Cause != "Authentication required. Check this MCP server's credentials and access permissions." {
				t.Fatalf("status = %+v, want auth_required and operator-facing cause", states)
			}
		})
	}
}

func TestStderrTailIsBoundedAndRedactsCredentialLikeText(t *testing.T) {
	var tail stderrTail
	_, _ = tail.Write([]byte(strings.Repeat("old diagnostic ", 400)))
	_, _ = tail.Write([]byte("Authorization: Bearer secret-token-value api_key=key-value ghp_123456789012345678901234567890123456"))
	got := tail.String()
	if len(got) > maxStderrTail {
		t.Fatalf("stderr tail length = %d, max %d", len(got), maxStderrTail)
	}
	for _, secret := range []string{"secret-token-value", "key-value", "ghp_123456789012345678901234567890123456"} {
		if strings.Contains(got, secret) {
			t.Errorf("stderr tail exposed %q: %s", secret, got)
		}
	}
	if !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("stderr tail has no redaction marker: %s", got)
	}
}
