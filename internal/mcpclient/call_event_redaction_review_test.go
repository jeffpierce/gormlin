package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Synthetic session ids: a distinctive core wrapped in the characters that
// quoting and escaping change (quote, backslash, parenthesis, slash, plus).
const (
	localCore, peerCore = "LOCALk9Q7zR", "PEERx8W2vT"
	localID, peerID     = `l"` + localCore + `\)/+`, `p"` + peerCore + `\'`
)

// noFragment fails when text holds any 6-byte piece of a core.
func noFragment(t *testing.T, where, text string, cores ...string) {
	t.Helper()
	for _, core := range cores {
		for i := 0; i+6 <= len(core); i++ {
			if strings.Contains(text, core[i:i+6]) {
				t.Fatalf("%s keeps %q of a secret: %s", where, core[i:i+6], text)
			}
		}
	}
}

func jsonInnerOf(s string) string { b, _ := json.Marshal(s); return string(b[1 : len(b)-1]) }

// sessionFixtures are the forms a session id reaches Gormlin's text in: the
// SDK's own errors (local id bare, both ids %q-quoted), a header or JSON key a
// server echoes, JSON escaped once and twice, a query string, and an id the
// caller does not know.
func sessionFixtures() map[string]string {
	return map[string]string{
		"sdk reconnect, bare":       "tools/call: failed to reconnect (session ID: " + localID + "): EOF",
		"sdk retries, bare at end":  "tools/call: exceeded 3 retries without progress (session ID: " + localID + ")",
		"sdk mismatch, both quoted": fmt.Sprintf("mismatching session IDs %q and %q", localID, peerID),
		"header echoed":             "server said: Mcp-Session-Id: " + peerCore + "; retry",
		"json key, peer":            `{"Mcp-Session-Id":` + strconv.Quote(peerID) + `}`,
		"json escaped once":         `{"error":"` + jsonInnerOf("bad session "+localID) + `"}`,
		"json in a json string":     `"{\"sessionId\":\"` + peerCore + `\"}"`,
		"json escaped twice, local": `"` + jsonInnerOf(`{"m":"`+jsonInnerOf(localID)+`"}`) + `"`,
		"query string":              "GET /mcp?session_id=" + url.QueryEscape(peerID) + "&x=1",
		"url-encoded local":         "path /s/" + url.PathEscape(localID) + "/x",
		"unknown local, bare":       "failed to connect (session ID: q)" + peerCore + "): session missing",
	}
}

// Sol's review of 2539e27: the scrub missed quoted and escaped ids, local and
// peer. Each form is scrubbed, and so is what the call's event and CallCause
// actually write: the record is the one diag emits, decoded from JSON.
func TestSessionIDsAreScrubbedInEveryForm(t *testing.T) {
	for name, text := range sessionFixtures() {
		t.Run(name, func(t *testing.T) {
			got := scrubSessionID(text, localID)
			noFragment(t, "scrub", got, localCore, peerCore)
			if !strings.Contains(got, sessionIDMarker) {
				t.Fatalf("no marker in %q", got)
			}
			// Through a real unit event: 500 bytes of lead put the id across
			// the 512-byte detail bound diag applies.
			var log lockedLog
			ctx, unit := diag.StartUnit(context.Background(), slog.New(slog.NewJSONHandler(&log, nil)), diag.UnitSpec{Kind: "mcp.call", Module: seam.ModuleMCPClient})
			cause := errors.New(strings.Repeat("x", 500) + " " + text)
			end := classifyCallFailure(ctx, wireSnapshot{}, fmt.Errorf("call: %w", cause), localID)
			end.record(unit)
			err := error(&CallFailure{err: cause, cause: end.cause})
			failure := errors.New("MCP call failed: " + end.word())
			unit.End(&failure)
			if !strings.Contains(log.buf.String(), `"msg":"unit.end"`) {
				t.Fatal("no unit.end record was written; the check would prove nothing")
			}
			noFragment(t, "unit.end record", log.buf.String(), localCore, peerCore)
			c, _ := CallCause(err)
			noFragment(t, "CallCause", c.Detail+strings.Join(c.Chain, " "), localCore, peerCore)
		})
	}
}
