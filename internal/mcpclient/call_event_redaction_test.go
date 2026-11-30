package mcpclient

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// The stderr tail used to cut to size before redacting (stderr_tail.go Write
// then String), so a credential whose prefix fell off the front was exposed:
// observed on the old code, "key=FRAGMENTSECRET99" with "api_" cut away.
func TestStderrTailRedactsBeforeCutting(t *testing.T) {
	const secret = "FRAGMENTSECRET99"
	key := "api_key=" + secret
	cases := map[string][]string{
		// The old cut fell 4 bytes into the key, on one line.
		"cut inside the key": {"lead " + key + strings.Repeat(" ", maxStderrTail-(len(key)-4))},
		// One line far longer than the window: no line break to trim at.
		"no line break": {strings.Repeat("ab ", stderrWindow/3) + key + strings.Repeat(" pad", maxStderrTail/4)},
		// Many small writes, the key split between two of them.
		"split writes": {strings.Repeat("noise line\n", 600), "api_k", "ey=" + secret, strings.Repeat(" ", maxStderrTail-8)},
		// The key's value at the very front of a window that lost its prefix.
		"value at the window front": {strings.Repeat("x", 10), "api_key=" + secret + strings.Repeat(" y", stderrWindow)},
	}
	for name, writes := range cases {
		t.Run(name, func(t *testing.T) {
			var tail stderrTail
			for _, w := range writes {
				_, _ = tail.Write([]byte(w))
			}
			got := tail.String()
			if len(got) > maxStderrTail {
				t.Fatalf("tail is %d bytes, max %d", len(got), maxStderrTail)
			}
			for n := 6; n <= len(secret); n++ {
				for i := 0; i+n <= len(secret); i++ {
					if strings.Contains(got, secret[i:i+n]) {
						t.Fatalf("tail exposes the fragment %q of the key: %q", secret[i:i+n], got[:min(len(got), 120)])
					}
				}
			}
		})
	}
}

// The MCP session id is never written, even when the server echoes it in its
// own error text, and a key that straddles the event's detail bound does not
// leave a fragment behind (diag redacts the whole detail, then bounds it).
func TestCallEventNeverPrintsSessionIDOrKeyFragment(t *testing.T) {
	const secret = "STRADDLINGSECRETVALUE42"
	var mu sync.Mutex
	var seen string
	rig := newEventRig(t, slog.LevelDebug, onToolsCall(func(w http.ResponseWriter, id json.RawMessage, sessionID string) {
		mu.Lock()
		seen = sessionID
		mu.Unlock()
		message := "session " + sessionID + " refused (session ID: " + sessionID + ") " +
			strings.Repeat("y ", 240) + "api_key=" + secret
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id),
			"error": map[string]any{"code": -32602, "message": message}})
		answerJSON(w, string(body))
	}))
	err := rig.call(context.Background(), "echo")
	if err == nil {
		t.Fatal("call succeeded")
	}
	mu.Lock()
	sessionID := seen
	mu.Unlock()
	if sessionID == "" {
		t.Fatal("the fixture issued no session id; the test proves nothing")
	}
	event := rig.onlyEvent()
	written, _ := json.Marshal(event)
	if strings.Contains(string(written), sessionID) {
		t.Fatalf("the event prints the MCP session id: %s", written)
	}
	if !strings.Contains(string(written), sessionIDMarker) {
		t.Fatalf("the session id was not replaced by its marker: %s", written)
	}
	for i := 0; i+6 <= len(secret); i++ {
		if strings.Contains(string(written), secret[i:i+6]) {
			t.Fatalf("the event exposes a key fragment %q: %s", secret[i:i+6], written)
		}
	}
	if cause, _ := CallCause(err); strings.Contains(cause.Detail, sessionID) {
		t.Fatalf("CallCause carries the raw session id: %q", cause.Detail)
	}
}

func TestScrubSessionIDCoversTheSDKFormats(t *testing.T) {
	for _, text := range []string{
		`sending "tools/call": failed to reconnect (session ID: abc123): EOF`,
		`mismatching session IDs "abc123" and "def456"`,
		`header Mcp-Session-Id: abc123`,
	} {
		got := scrubSessionID(text, "")
		if strings.Contains(got, "abc123") || strings.Contains(got, "def456") {
			t.Fatalf("scrub(%q) = %q", text, got)
		}
	}
	if got := scrubSessionID("server says abc123 is gone", "abc123"); strings.Contains(got, "abc123") {
		t.Fatalf("known id not scrubbed: %q", got)
	}
}
