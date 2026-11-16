package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// samplingTools has "summarize", which asks the client to run a model and
// returns what came back. On the older protocol the SDK server sends it as a
// sampling/createMessage request of its own.
func samplingTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{Name: "summarize"}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		response, ok := req.Params.InputResponses["draft"]
		if !ok {
			return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{"draft": &mcp.CreateMessageParams{MaxTokens: 64,
				SystemPrompt: "Answer in one line.", ModelPreferences: &mcp.ModelPreferences{Hints: []*mcp.ModelHint{{Name: "some-other-model"}}},
				Messages: []*mcp.SamplingMessage{{Role: "user", Content: &mcp.TextContent{Text: "Summarize: alpha beta"}}}}}}, nil, nil
		}
		result := response.(*mcp.CreateMessageWithToolsResult)
		text := result.Content[0].(*mcp.TextContent).Text
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("summary=%s model=%s", text, result.Model)}}}, nil, nil
	})
}

// fakeRoute stands in for the agent's route behind tools.ExecutionContext.Sample.
type fakeRoute struct {
	mu   sync.Mutex
	seen []seam.MCPSamplingRequest
	fail error
	hold bool
}

func (f *fakeRoute) sample(ctx context.Context, in seam.MCPSamplingRequest) (seam.MCPSamplingReply, error) {
	f.mu.Lock()
	f.seen = append(f.seen, in)
	f.mu.Unlock()
	if f.hold {
		<-ctx.Done()
		return seam.MCPSamplingReply{}, errors.New("The turn was stopped before the model answered the server's request.")
	}
	if f.fail != nil {
		return seam.MCPSamplingReply{UsageAttemptID: "held-attempt", Model: "agent-model"}, f.fail
	}
	return seam.MCPSamplingReply{Text: "alpha and beta", Model: "agent-model", StopReason: seam.StopReasonEndTurn, UsageAttemptID: "attempt-7",
		BillingLaneID: "agent-lane", MaxTokens: in.MaxTokens, InputTokensEstimate: 12, OutputTokensEstimate: 4}, nil
}

func (f *fakeRoute) requests() []seam.MCPSamplingRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seam.MCPSamplingRequest(nil), f.seen...)
}

func eventually(t *testing.T, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !done() && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if !done() {
		t.Fatal("the expected state was not reached")
	}
}

func samplingContext(ctx context.Context, tier seam.PermissionTier, route *fakeRoute) context.Context {
	ctx = callContext(ctx, "conversation-1", "operation-1", "tool-call-1", "")
	execution := tools.ExecutionContextFrom(ctx)
	execution.PermissionTier = seam.ResolvedPermissionTier{Tier: tier}
	execution.Model, execution.StandingAgentID, execution.Sample = "agent-model", "agent", route.sample
	return tools.WithExecutionContext(ctx, execution)
}

type noConfig struct{}

func (noConfig) ReadConfig(context.Context) (seam.ConfigView, error) {
	return seam.ConfigView{}, errors.New("no config")
}
func (noConfig) ApplyConfig(context.Context, seam.ConfigApplyCommand) (seam.ConfigApplyReceipt, error) {
	return seam.ConfigApplyReceipt{}, errors.New("no config")
}

// withConsent installs the real tool-permission authority on the harness's
// own question owner, so its card is the one the person answers.
func withConsent(t *testing.T, h *harness) {
	authority, err := toolperm.New(toolperm.Deps{Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{}, 1 },
		Questions: h.questions, Config: noConfig{}})
	if err != nil {
		t.Fatal(err)
	}
	h.manager.SetSamplingConsent(authority)
}

func TestSamplingRunsTheAgentsRouteUnderFullAccessWithoutAsking(t *testing.T) {
	for _, protocol := range []string{modernProtocol, legacyProtocol} {
		t.Run(protocol, func(t *testing.T) {
			h := newHarness(t, fakeServerSetup{versions: []string{protocol}, tools: samplingTools}, "")
			withConsent(t, h)
			route := &fakeRoute{}
			outcome := waitCall(t, h.callAsync(samplingContext(context.Background(), seam.PermissionTierFull, route), "summarize"))
			if outcome.err != nil || text(outcome.result) != "summary=alpha and beta model=agent-model" || len(h.questions.Pending()) != 0 {
				t.Fatalf("call = %q, %v", text(outcome.result), outcome.err)
			}
			if seen := route.requests(); len(seen) != 1 || seen[0].Server != "asking" || seen[0].SystemPrompt != "Answer in one line." ||
				seen[0].MaxTokens != 64 || seen[0].Messages[0].Text != "Summarize: alpha beta" {
				t.Fatalf("route was asked %+v", seen)
			}
			if len(outcome.result.Notes) != 1 || !strings.Contains(outcome.result.Notes[0], `"asking" ran this conversation's model (agent-model)`) ||
				!strings.Contains(outcome.result.Notes[0], "another model") {
				t.Fatalf("call notes = %q", outcome.result.Notes)
			}
			if lines := h.log.lines("kind=sampling", "outcome=answered", "consent=ran", "consent_why=full_access", "model=agent-model",
				"lane=agent-lane", "hint_ignored=true"); len(lines) != 1 {
				t.Fatalf("sampling receipts = %v", h.log.lines("kind=sampling"))
			}
			if len(h.log.lines("Summarize: alpha", "level=INFO")) != 0 || len(h.log.lines("alpha and beta")) != 0 {
				t.Fatal("the server's prompt or the reply reached the log")
			}
			h.receipts()
		})
	}
}

func TestSamplingBelowFullAccessAsksThroughThePermissionCard(t *testing.T) {
	for _, protocol := range []string{modernProtocol, legacyProtocol} {
		for _, allow := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/allow=%v", protocol, allow), func(t *testing.T) {
				h := newHarness(t, fakeServerSetup{versions: []string{protocol}, tools: samplingTools}, "")
				withConsent(t, h)
				route, recorder := &fakeRoute{}, &parkRecorder{}
				done := h.callAsync(withPark(samplingContext(context.Background(), seam.PermissionTierProject, route), recorder), "summarize")
				card := h.answerNext(func(q askuser.Question) askuser.Answer {
					choice := 0
					if !allow {
						choice = 3
					}
					return askuser.Answer{QuestionID: q.ID, CommandID: "consent", Outcome: askuser.OutcomeSelected, Selected: []int{choice}}
				})
				if !strings.Contains(card.Question, `The MCP server "asking" asks to run this conversation's model once`) ||
					!strings.Contains(card.Question, "Summarize: alpha beta") || card.Options[0].Label != "Allow once" {
					t.Fatalf("consent card = %q / %+v", card.Question, card.Options)
				}
				outcome := waitCall(t, done)
				recorder.waitFor(t, "park:tool-call-1,resume:tool-call-1")
				if allow && (outcome.err != nil || text(outcome.result) != "summary=alpha and beta model=agent-model") {
					t.Fatalf("allowed call = %q, %v", text(outcome.result), outcome.err)
				}
				if !allow && (outcome.err == nil || !strings.Contains(outcome.err.Error(), "did not allow this server to run the agent's model") || len(route.requests()) != 0) {
					t.Fatalf("denied call = %q, %v; route asked %d times", text(outcome.result), outcome.err, len(route.requests()))
				}
				h.receipts()
			})
		}
	}
}

func TestSamplingHeldAtACeilingIsTheServersProtocolError(t *testing.T) {
	for _, protocol := range []string{modernProtocol, legacyProtocol} {
		t.Run(protocol, func(t *testing.T) {
			h := newHarness(t, fakeServerSetup{versions: []string{protocol}, tools: samplingTools}, "")
			const held = "A usage ceiling holds this conversation's requests, so the server's request was not run: the money ceiling is reached."
			route := &fakeRoute{fail: errors.New(held)}
			outcome := waitCall(t, h.callAsync(samplingContext(context.Background(), seam.PermissionTierFull, route), "summarize"))
			if outcome.err == nil || outcome.err.Error() != held {
				t.Fatalf("held call = %q, %v", text(outcome.result), outcome.err)
			}
			if len(h.log.lines("kind=sampling", "outcome=refused", "cause=model_request_failed", "usage_attempt_id=held-attempt")) != 1 {
				t.Fatalf("held receipt = %v", h.log.lines("kind=sampling"))
			}
			h.receipts()
		})
	}
}

func TestStoppedTurnCancelsTheSamplingRequest(t *testing.T) {
	for _, protocol := range []string{modernProtocol, legacyProtocol} {
		t.Run(protocol, func(t *testing.T) {
			h := newHarness(t, fakeServerSetup{versions: []string{protocol}, tools: samplingTools}, "")
			route := &fakeRoute{hold: true}
			ctx, stop := context.WithCancel(context.Background())
			done := h.callAsync(samplingContext(ctx, seam.PermissionTierFull, route), "summarize")
			eventually(t, func() bool { return len(route.requests()) == 1 })
			stop()
			if outcome := waitCall(t, done); outcome.err == nil {
				t.Fatalf("stopped call returned %q", text(outcome.result))
			}
			eventually(t, func() bool { return len(h.log.lines("kind=sampling", "outcome=cancelled", "cause=turn_stopped")) == 1 })
			h.receipts()
		})
	}
}
