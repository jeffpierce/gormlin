package managedbroker

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMCPStartupDetailsAreScopedAndBodySafe(t *testing.T) {
	params := []byte(`{"name":"gormlin_host","status":"failed","failureReason":"reauthenticationRequired","error":"connection timeout at http://127.0.0.1:1234/private-token"}`)
	details := mcpStartupDetails(params)
	if len(details) == 0 {
		t.Fatal("expected scoped server status")
	}
	encoded, err := json.Marshal(details)
	if err != nil {
		t.Fatal(err)
	}
	value := string(encoded)
	for _, expected := range []string{"gormlin_host", "failed", "reauthentication_required", "timeout"} {
		if !strings.Contains(value, expected) {
			t.Fatalf("safe status field %q missing from %s", expected, value)
		}
	}
	for _, secret := range []string{"127.0.0.1", "private-token"} {
		if strings.Contains(value, secret) {
			t.Fatalf("provider error text leaked through status details: %s", value)
		}
	}
	if mcpStartupDetails([]byte(`{"name":"other","status":"ready"}`)) != nil {
		t.Fatal("unrelated MCP server status should not be attributed to Gormlin")
	}
}
