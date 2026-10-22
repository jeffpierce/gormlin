// ported from gormlin-app internal/mcp/server/writejson_wire_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the raw-map result the quarry's notify tool returned becomes
// a tools.JSONResult, which is W's registry-shaped equivalent of "a tool that
// returns a marshalled value rather than a hand-built text block"; the bytes
// still pass through writeJSON's json.Encoder, which is what this test exists
// to check.
// divergences: none.
//
// The six-byte HTML-escape sequences this test checks for are built from rune
// constants rather than typed as backslash-u literals, because a backslash-u
// sequence typed directly into a tool-call argument risks being JSON-decoded by
// a calling harness before it ever reaches disk — the exact failure mode this
// check exists to investigate.
package toolface

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestWireBody_PreservesLiteralAngleBracketsAndAmpersand(t *testing.T) {
	payload := "Task " + string(rune(0x3C)) + "urgent" + string(rune(0x3E)) + " " + string(rune(0x26)) + " important"
	notify := fakeFamily{
		name: "notify",
		run: func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
			return tools.JSONResult(map[string]any{"title": payload})
		},
	}
	ts := httptest.NewServer(newTestServer(notify).HTTPHandler())
	defer ts.Close()

	resp := post(t, ts, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"notify","arguments":{}}}`, nil)
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	body := string(raw)

	backslash := string(rune(0x5C))
	escLt := backslash + "u003c" // the six literal bytes: \ u 0 0 3 c
	escGt := backslash + "u003e"
	escAmp := backslash + "u0026"

	litLt := string(rune(0x3C)) + "urgent" + string(rune(0x3E))
	litAmp := string(rune(0x26))

	// The six-byte HTML-escape sequences MUST NOT appear on the wire.
	for _, esc := range []string{escLt, escGt, escAmp} {
		if strings.Contains(body, esc) {
			t.Errorf("wire body contains HTML-escape sequence %q — writeJSON is escaping the outbound response: %s", esc, body)
		}
	}
	// The literal single-byte characters MUST appear on the wire, unescaped.
	for _, lit := range []string{litLt, litAmp} {
		if !strings.Contains(body, lit) {
			t.Errorf("wire body missing literal %q — got: %s", lit, body)
		}
	}
}
