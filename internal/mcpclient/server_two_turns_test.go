package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// twoTurnTools has "who", which waits until two calls are in flight and then
// asks a question naming its caller, so both questions are asked while both
// conversations are using the server.
func twoTurnTools(server *mcp.Server) {
	var mu sync.Mutex
	arrived := 0
	both := make(chan struct{})
	mcp.AddTool(server, &mcp.Tool{Name: "who"}, func(ctx context.Context, req *mcp.CallToolRequest, in struct {
		Who string `json:"who"`
	}) (*mcp.CallToolResult, any, error) {
		response, answered := req.Params.InputResponses["name"]
		if !answered {
			mu.Lock()
			if arrived++; arrived == 2 {
				close(both)
			}
			mu.Unlock()
			select {
			case <-both:
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
			return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{"name": &mcp.ElicitParams{Message: "Question for " + in.Who,
				RequestedSchema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}`)}}}, nil, nil
		}
		result := response.(*mcp.ElicitResult)
		line := fmt.Sprintf("who=%s action=%s name=%v", in.Who, result.Action, result.Content["name"])
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: line}}}, nil, nil
	})
}

// holdQuestionRepliesUntilBoth keeps each question's reply from reaching its
// tool call until the client has replied to both questions. On the older
// HTTP+SSE transport the server sends the two questions from separate
// goroutines; without this, the first call could finish (refused) before the
// second question reached the client, which would then see one call in flight
// and tie the question to it. Holding the replies makes both questions arrive
// while both conversations are using the server, which is the case under test.
func holdQuestionRepliesUntilBoth(server *mcp.Server) {
	var mu sync.Mutex
	replied := 0
	both := make(chan struct{})
	server.AddSendingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			if method != "elicitation/create" {
				return result, err
			}
			mu.Lock()
			if replied++; replied == 2 {
				close(both)
			}
			mu.Unlock()
			select {
			case <-both:
			case <-ctx.Done():
			}
			return result, err
		}
	})
}

func (h *harness) callWho(who string) <-chan callOutcome {
	done := make(chan callOutcome, 1)
	ctx := callContext(context.Background(), "conversation-"+who, "operation-"+who, "tool-call-"+who, "")
	go func() {
		result, err := h.manager.Call(ctx, h.name, "who", json.RawMessage(`{"who":"`+who+`"}`))
		done <- callOutcome{result, err}
	}()
	return done
}

// On streamable HTTP a server's question made while serving a call travels on
// that call's response stream: each question reaches its own conversation.
func TestTwoTurnsQuestionsReachTheirOwnConversations(t *testing.T) {
	h := newHarness(t, fakeServerSetup{versions: []string{legacyProtocol}, tools: twoTurnTools}, "")
	doneA, doneB := h.callWho("A"), h.callWho("B")
	for range 2 {
		h.answerNext(func(q askuser.Question) askuser.Answer {
			who := strings.TrimPrefix(q.Question, "Question for ")
			if string(q.ConversationID) != "conversation-"+who || string(q.OperationID) != "operation-"+who {
				t.Errorf("question for %s shown in %s / %s", who, q.ConversationID, q.OperationID)
			}
			return askuser.Answer{QuestionID: q.ID, CommandID: seam.OpaqueID("answer-" + who), Outcome: askuser.OutcomeSubmitted,
				Values: map[string]askuser.FieldValue{"name": {Text: ptr("name-" + who)}}}
		})
	}
	for who, done := range map[string]<-chan callOutcome{"A": doneA, "B": doneB} {
		outcome := waitCall(t, done)
		if want := "who=" + who + " action=accept name=name-" + who; outcome.err != nil || text(outcome.result) != want {
			t.Fatalf("call %s = %q, %v; want %q", who, text(outcome.result), outcome.err, want)
		}
	}
	if lines := h.log.lines("kind=elicitation", "outcome=answered", "server_request_id="); len(lines) != 2 {
		t.Fatalf("answered receipts = %v", lines)
	}
	h.receipts()
}

// The older HTTP+SSE transport carries every server message on one stream, so
// when two conversations share the server's one session nothing says which
// call a question was for: it is refused, and each call's result says why in
// a plain sentence.
func TestTwoTurnsWithoutARelationRefuseInPlainWords(t *testing.T) {
	h := newHarness(t, fakeServerSetup{versions: []string{legacyProtocol}, sse: true, shared: true, tools: func(server *mcp.Server) {
		twoTurnTools(server)
		holdQuestionRepliesUntilBoth(server)
	}}, "")
	doneA, doneB := h.callWho("A"), h.callWho("B")
	const sentence = "This server asked a question while two conversations were using it, and its protocol version cannot say which one it was for."
	for who, done := range map[string]<-chan callOutcome{"A": doneA, "B": doneB} {
		outcome := waitCall(t, done)
		if outcome.err == nil || outcome.err.Error() != sentence {
			t.Fatalf("call %s = %q, %v; want the plain refusal", who, text(outcome.result), outcome.err)
		}
	}
	if len(h.questions.Pending()) != 0 {
		t.Fatal("a question with no known conversation reached the card")
	}
	if lines := h.log.lines("kind=elicitation", "outcome=refused", "cause=unrelated_request_during_several_conversations"); len(lines) != 2 {
		t.Fatalf("refusal receipts = %v", h.log.lines("server request settled"))
	}
	h.receipts()
}

// Without Shared, each conversation has its own session, so even on the older
// HTTP+SSE transport each question arrives on the session of the one
// conversation it is for, and reaches that conversation.
func TestTwoTurnsOnOwnSessionsReachTheirConversationsOverSSE(t *testing.T) {
	h := newHarness(t, fakeServerSetup{versions: []string{legacyProtocol}, sse: true, tools: func(server *mcp.Server) {
		twoTurnTools(server)
		holdQuestionRepliesUntilBoth(server)
	}}, "")
	doneA, doneB := h.callWho("A"), h.callWho("B")
	for range 2 {
		h.answerNext(func(q askuser.Question) askuser.Answer {
			who := strings.TrimPrefix(q.Question, "Question for ")
			if string(q.ConversationID) != "conversation-"+who || string(q.OperationID) != "operation-"+who {
				t.Errorf("question for %s shown in %s / %s", who, q.ConversationID, q.OperationID)
			}
			return askuser.Answer{QuestionID: q.ID, CommandID: seam.OpaqueID("answer-" + who), Outcome: askuser.OutcomeSubmitted,
				Values: map[string]askuser.FieldValue{"name": {Text: ptr("name-" + who)}}}
		})
	}
	for who, done := range map[string]<-chan callOutcome{"A": doneA, "B": doneB} {
		outcome := waitCall(t, done)
		if want := "who=" + who + " action=accept name=name-" + who; outcome.err != nil || text(outcome.result) != want {
			t.Fatalf("call %s = %q, %v; want %q", who, text(outcome.result), outcome.err, want)
		}
	}
	h.receipts()
}
