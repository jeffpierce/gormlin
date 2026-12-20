package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The properties are written subscribe first; the card keeps that order.
const profileSchema = `{"type":"object","properties":{"subscribe":{"type":"boolean","title":"Send me updates"},"name":{"type":"string","title":"Your name","minLength":1}},"required":["name"]}`

// askingTools is a server whose tools ask the person through the protocol's
// own input requests. On a protocol before input rounds the SDK server turns
// them into elicitation/create requests and calls the tool again, so one
// server serves both paths.
func askingTools(seen chan<- string, capabilities chan<- *mcp.ClientCapabilities) func(*mcp.Server) {
	report := func(line string) {
		select {
		case seen <- line:
		default:
		}
	}
	ask := func(key string, params *mcp.ElicitParams, state string) mcp.ToolHandlerFor[struct{}, any] {
		return func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			if capabilities != nil && req.Session.InitializeParams() != nil {
				select {
				case capabilities <- req.Session.InitializeParams().Capabilities:
				default:
				}
			}
			response, ok := req.Params.InputResponses[key]
			if !ok {
				return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{key: params}, RequestState: state}, nil, nil
			}
			result := response.(*mcp.ElicitResult)
			line := fmt.Sprintf("action=%s state=%s name=%v subscribe=%v", result.Action, req.Params.RequestState, result.Content["name"], result.Content["subscribe"])
			report(line)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: line}}}, nil, nil
		}
	}
	return func(server *mcp.Server) {
		mcp.AddTool(server, &mcp.Tool{Name: "profile"}, ask("ask", &mcp.ElicitParams{Message: "Who should the report go to?", RequestedSchema: json.RawMessage(profileSchema)}, "profile-1"))
		mcp.AddTool(server, &mcp.Tool{Name: "nested"}, ask("ask", &mcp.ElicitParams{Message: "Fill this in",
			RequestedSchema: json.RawMessage(`{"type":"object","properties":{"address":{"type":"object","properties":{"street":{"type":"string"}}}}}`)}, "nested-1"))
		mcp.AddTool(server, &mcp.Tool{Name: "link"}, ask("open", &mcp.ElicitParams{Mode: "url", Message: "Sign in to continue",
			URL: "https://example.test/sign-in?step=1", ElicitationID: "link-1"}, "link-1"))
	}
}

func ptr[T any](value T) *T { return &value }

type callOutcome struct {
	result seam.MCPCallResult
	err    error
}

func (h *harness) callAsync(ctx context.Context, tool string) <-chan callOutcome {
	done := make(chan callOutcome, 1)
	go func() {
		result, err := h.manager.Call(ctx, h.name, tool, nil)
		done <- callOutcome{result, err}
	}()
	return done
}

func waitCall(t *testing.T, done <-chan callOutcome) callOutcome {
	t.Helper()
	select {
	case outcome := <-done:
		return outcome
	case <-time.After(15 * time.Second):
		t.Fatal("tool call did not finish")
		return callOutcome{}
	}
}

func TestServerQuestionIsAnsweredOnTheCard(t *testing.T) {
	for _, protocol := range []string{modernProtocol, legacyProtocol} {
		t.Run(protocol, func(t *testing.T) {
			capabilities := make(chan *mcp.ClientCapabilities, 4)
			h := newHarness(t, fakeServerSetup{versions: []string{protocol}, tools: askingTools(nil, capabilities)}, t.TempDir())
			done := h.callAsync(callContext(context.Background(), "conversation-1", "operation-1", "tool-call-1", t.TempDir()), "profile")
			q := h.waitQuestion()
			if q.MCPServer != "asking" || q.Question != "Who should the report go to?" || q.ConversationID != "conversation-1" || q.OperationID != "operation-1" {
				t.Fatalf("card question = %+v", q)
			}
			if len(q.Form) != 2 || q.Form[0].Name != "subscribe" || q.Form[0].Kind != askuser.FieldBoolean || q.Form[1].Kind != askuser.FieldText || !q.Form[1].Required {
				t.Fatalf("form = %+v, want subscribe (yes/no) then the required name, in written order", q.Form)
			}
			if _, err := h.questions.Answer(askuser.Answer{QuestionID: q.ID, CommandID: "empty", Outcome: askuser.OutcomeSubmitted,
				Values: map[string]askuser.FieldValue{"subscribe": {Bool: ptr(true)}, "name": {Text: ptr("")}}}); err == nil {
				t.Fatal("an empty name passed the server's minLength")
			}
			h.answerNext(func(q askuser.Question) askuser.Answer {
				return askuser.Answer{QuestionID: q.ID, CommandID: "send", Outcome: askuser.OutcomeSubmitted,
					Values: map[string]askuser.FieldValue{"subscribe": {Bool: ptr(true)}, "name": {Text: ptr("Ada")}}}
			})
			outcome := waitCall(t, done)
			if outcome.err != nil || text(outcome.result) != "action=accept state=profile-1 name=Ada subscribe=true" {
				t.Fatalf("call = %q, %v", text(outcome.result), outcome.err)
			}
			if got := h.log.lines("kind=elicitation", "outcome=answered", "conversation_id=conversation-1", "operation_id=operation-1"); len(got) != 1 {
				t.Fatalf("answered receipts = %v", got)
			}
			// One receipt for the server's own connection, one for the
			// conversation's session that served the call.
			if lines := h.log.lines("capabilities negotiated", "protocol_version="+protocol, "sampling=true", "sampling_tools=false"); len(lines) != 2 ||
				len(h.log.lines("capabilities negotiated", "session_conversation=conversation-1")) != 1 {
				t.Fatalf("capability receipt = %v", lines)
			}
			if protocol == legacyProtocol {
				caps := <-capabilities
				if caps.Elicitation == nil || caps.Elicitation.Form == nil || caps.Elicitation.URL == nil || !caps.Roots.ListChanged ||
					caps.Sampling == nil || caps.Sampling.Tools != nil || caps.Sampling.Context != nil {
					t.Fatalf("server saw capabilities %+v", caps)
				}
			}
			h.receipts()
		})
	}
}

func TestServerQuestionDeclineAndDismissMapToProtocolActions(t *testing.T) {
	for _, protocol := range []string{modernProtocol, legacyProtocol} {
		for _, answer := range []struct {
			outcome askuser.Outcome
			want    string
		}{{askuser.OutcomeDeclined, "action=decline"}, {askuser.OutcomeDismissed, "action=cancel"}} {
			t.Run(protocol+"/"+string(answer.outcome), func(t *testing.T) {
				h := newHarness(t, fakeServerSetup{versions: []string{protocol}, tools: askingTools(nil, nil)}, "")
				done := h.callAsync(callContext(context.Background(), "conversation-1", "operation-1", "tool-call-1", ""), "profile")
				h.answerNext(func(q askuser.Question) askuser.Answer {
					return askuser.Answer{QuestionID: q.ID, CommandID: "answer", Outcome: answer.outcome}
				})
				outcome := waitCall(t, done)
				if outcome.err != nil || !strings.HasPrefix(text(outcome.result), answer.want+" ") {
					t.Fatalf("call = %q, %v; want %s", text(outcome.result), outcome.err, answer.want)
				}
				h.receipts()
			})
		}
	}
}

func TestStoppedTurnCancelsTheOpenQuestion(t *testing.T) {
	for _, protocol := range []string{modernProtocol, legacyProtocol} {
		t.Run(protocol, func(t *testing.T) {
			seen := make(chan string, 4)
			h := newHarness(t, fakeServerSetup{versions: []string{protocol}, tools: askingTools(seen, nil)}, "")
			ctx, stop := context.WithCancel(context.Background())
			done := h.callAsync(callContext(ctx, "conversation-1", "operation-1", "tool-call-1", ""), "profile")
			h.waitQuestion()
			stop()
			if outcome := waitCall(t, done); outcome.err == nil {
				t.Fatalf("stopped call returned %q", text(outcome.result))
			}
			deadline := time.Now().Add(5 * time.Second)
			for len(h.questions.Pending()) != 0 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			if len(h.questions.Pending()) != 0 {
				t.Fatal("the question stayed on the card after the turn stopped")
			}
			// Both protocols: the server reads the person's cancel. On the older
			// one it arrives before the call's own cancellation, which would
			// otherwise withdraw the question unanswered.
			select {
			case line := <-seen:
				if !strings.HasPrefix(line, "action=cancel ") {
					t.Fatalf("server was told %q, want the protocol's cancel", line)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the server was not told the question was cancelled")
			}
			for len(h.log.lines("kind=elicitation", "outcome=cancelled", "cause=turn_stopped")) == 0 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			if len(h.log.lines("kind=elicitation", "outcome=cancelled", "cause=turn_stopped")) != 1 {
				t.Fatalf("no cancelled receipt: %v", h.log.lines("server request settled"))
			}
			h.receipts()
		})
	}
}

func TestUnrenderableFormIsDeclinedAndLinkQuestionShowsTheURL(t *testing.T) {
	h := newHarness(t, fakeServerSetup{versions: []string{modernProtocol}, tools: askingTools(nil, nil)}, "")
	outcome := waitCall(t, h.callAsync(callContext(context.Background(), "conversation-1", "operation-1", "tool-call-1", ""), "nested"))
	if outcome.err != nil || !strings.HasPrefix(text(outcome.result), "action=decline ") {
		t.Fatalf("nested form call = %q, %v", text(outcome.result), outcome.err)
	}
	if len(h.log.lines("outcome=refused", "cause=field_kind_unsupported", "sent=decline")) != 1 || len(h.questions.Pending()) != 0 {
		t.Fatal("a form the card cannot show was not declined with its cause")
	}
	done := h.callAsync(callContext(context.Background(), "conversation-1", "operation-2", "tool-call-2", ""), "link")
	q := h.answerNext(func(q askuser.Question) askuser.Answer {
		return askuser.Answer{QuestionID: q.ID, CommandID: "open", Outcome: askuser.OutcomeSubmitted}
	})
	if q.URL != "https://example.test/sign-in?step=1" || len(q.Form) != 0 {
		t.Fatalf("link question = %+v", q)
	}
	if outcome := waitCall(t, done); outcome.err != nil || text(outcome.result) != "action=accept state=link-1 name=<nil> subscribe=<nil>" {
		t.Fatalf("link call = %q, %v", text(outcome.result), outcome.err)
	}
	h.receipts()
}
