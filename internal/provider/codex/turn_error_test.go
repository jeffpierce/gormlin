package codex

import (
	"encoding/json"
	"testing"
)

// The app-server TurnError.codexErrorInfo union is a camelCase string for
// unit variants and a single-key object carrying httpStatusCode for the
// connection variants (codex-cli 0.163 schema). Both must name a cause.
func TestDecodeTurnErrorReadsCodexErrorInfoUnion(t *testing.T) {
	for _, tc := range []struct {
		raw, reason string
		status      int
	}{
		{`{"message":"You've hit your usage limit.","codexErrorInfo":"usageLimitExceeded"}`, "usage_limit_exceeded", 0},
		{`{"message":"too long","codexErrorInfo":"contextWindowExceeded","additionalDetails":null}`, "context_window_exceeded", 0},
		{`{"message":"502","codexErrorInfo":{"responseStreamDisconnected":{"httpStatusCode":502}}}`, "server_unavailable", 502},
		{`{"message":"x","codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":null}}}`, "http_connection_failed", 0},
		// Witnessed from codex-cli 0.163 with no sign-in: a 401 must read as sign-in, not network.
		{`{"message":"unexpected status 401 Unauthorized","codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":401}},"additionalDetails":null,"misalignment":null}`, "unauthorized", 401},
		{`{"message":"x","codexErrorInfo":"somethingNew"}`, "other", 0},
		{`{"message":"x"}`, "unclassified", 0},
	} {
		got, ok := decodeTurnError(json.RawMessage(tc.raw))
		if !ok || got.Reason != tc.reason || got.HTTPStatus != tc.status {
			t.Fatalf("%s: got %+v ok=%v want reason=%s status=%d", tc.raw, got, ok, tc.reason, tc.status)
		}
	}
	if _, ok := decodeTurnError(json.RawMessage(`null`)); ok {
		t.Fatal("null turn error must leave the caller's fallback cause in place")
	}
}
