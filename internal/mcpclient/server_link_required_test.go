package mcpclient

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// gatedTools has "gated", which refuses its first call with error -32042
// naming one link, and answers every later call.
func gatedTools(calls *atomic.Int32) func(*mcp.Server) {
	return func(server *mcp.Server) {
		mcp.AddTool(server, &mcp.Tool{Name: "gated"}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			if calls.Add(1) == 1 {
				return nil, nil, mcp.URLElicitationRequiredError([]*mcp.ElicitParams{{Mode: "url", Message: "Sign in to the example service first",
					URL: "https://example.test/sign-in?from=gated", ElicitationID: "link-1"}})
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "signed in"}}}, nil, nil
		})
	}
}

func TestLinkRequiredIsShownThenTheCallIsSentAgain(t *testing.T) {
	var calls atomic.Int32
	h := newHarness(t, fakeServerSetup{versions: []string{legacyProtocol}, tools: gatedTools(&calls)}, "")
	recorder := &parkRecorder{}
	done := h.callAsync(withPark(callContext(context.Background(), "conversation-1", "operation-1", "tool-call-1", ""), recorder), "gated")
	q := h.answerNext(func(q askuser.Question) askuser.Answer {
		return askuser.Answer{QuestionID: q.ID, CommandID: "open", Outcome: askuser.OutcomeSubmitted}
	})
	if q.URL != "https://example.test/sign-in?from=gated" || q.MCPServer != "asking" || q.ConversationID != "conversation-1" {
		t.Fatalf("link card = %+v", q)
	}
	// While the person finishes in the browser the call reads as waiting on them.
	recorder.waitFor(t, "park:tool-call-1,resume:tool-call-1,park:tool-call-1")
	select {
	case outcome := <-done:
		t.Fatalf("the call was sent again before the server said the link was finished: %q, %v", text(outcome.result), outcome.err)
	default:
	}
	for session := range h.server.Sessions() {
		if err := session.NotifyElicitationComplete(context.Background(), &mcp.ElicitationCompleteParams{ElicitationID: "link-1"}); err != nil {
			t.Fatal(err)
		}
	}
	outcome := waitCall(t, done)
	if outcome.err != nil || text(outcome.result) != "signed in" || calls.Load() != 2 {
		t.Fatalf("call = %q, %v after %d server calls", text(outcome.result), outcome.err, calls.Load())
	}
	recorder.waitFor(t, "park:tool-call-1,resume:tool-call-1,park:tool-call-1,resume:tool-call-1")
	if len(h.log.lines("link required finished", "links=1")) != 1 || len(h.log.lines("path=link_required", "outcome=answered", "input_request_id=link-1")) != 1 {
		t.Fatalf("link receipts = %v", h.log.lines("link"))
	}
	h.receipts()
}

func TestDeclinedLinkEndsTheCallInPlainWords(t *testing.T) {
	var calls atomic.Int32
	h := newHarness(t, fakeServerSetup{versions: []string{legacyProtocol}, tools: gatedTools(&calls)}, "")
	done := h.callAsync(callContext(context.Background(), "conversation-1", "operation-1", "tool-call-1", ""), "gated")
	h.answerNext(func(q askuser.Question) askuser.Answer {
		return askuser.Answer{QuestionID: q.ID, CommandID: "no", Outcome: askuser.OutcomeDeclined}
	})
	outcome := waitCall(t, done)
	if outcome.err == nil || outcome.err.Error() != "The server needs a link opened before this call can run, and you declined it." || calls.Load() != 1 {
		t.Fatalf("declined link call = %q, %v after %d server calls", text(outcome.result), outcome.err, calls.Load())
	}
	h.receipts()
}
