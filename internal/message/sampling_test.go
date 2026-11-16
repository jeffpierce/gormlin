package message

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// samplingUsage records the attempts the usage owner admits; refuse makes
// it hold every attempt at a ceiling.
type samplingUsage struct {
	mu       sync.Mutex
	begun    []seam.UsageAttribution
	finished int
	refuse   error
}

func (u *samplingUsage) BeginAttempt(_ context.Context, attribution seam.UsageAttribution) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.refuse != nil {
		return u.refuse
	}
	u.begun = append(u.begun, attribution)
	return nil
}
func (*samplingUsage) MarkEffect(context.Context, seam.OpaqueID, seam.UsageEffect) error { return nil }
func (*samplingUsage) Observe(context.Context, seam.OpaqueID, seam.UsageObservation) error {
	return nil
}
func (u *samplingUsage) FinishAttempt(context.Context, seam.OpaqueID, seam.UsageAttemptResult) error {
	u.mu.Lock()
	u.finished++
	u.mu.Unlock()
	return nil
}

// samplingTurnJob is a live turn mid tool call: its own request carries the
// conversation, the agent's prompt and host tools, and its attempt is live.
func samplingTurnJob(adapter seam.ProviderAdapter) *dispatchJob {
	op := &opState{operationID: "operation-1", traceID: "trace-1", attemptID: "turn-attempt"}
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		VendorModelID: "agent-model", ExecutionMode: seam.ExecutionModeOrdinary}
	base := seam.DispatchRequest{Binding: binding, Credential: fakeHandle{ref: "credential", gen: 1}, MaxTokens: 4096,
		Command:         seam.SendCommand{ConversationID: "conversation-1", Input: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "the person's own message"}}}},
		History:         seam.Transcript{Entries: []seam.TranscriptEntry{{MessageID: "m1", Input: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "earlier private conversation"}}}}}},
		AgentDefinition: &seam.StandingAgentDefinition{}, HostTools: &seam.HostToolControl{}, GoalInstructions: "the agent's goal"}
	return &dispatchJob{op: op, binding: binding, cmd: base.Command, policyOuterRequest: &base,
		provider: providerSnapshot{adapter: adapter, hasMetadata: true,
			metadata: seam.UsageBindingMetadata{VendorID: "vendor", BillingLaneID: "agent-lane", IntendedClass: "api"}}}
}

func samplingAuthority(usage *samplingUsage) *Authority {
	return &Authority{requestPacer: newProviderPacer(0), log: slog.New(slog.NewTextHandler(io.Discard, nil)), usageStore: usage,
		inFlight: map[seam.OpaqueID]*opState{}}
}

func TestSamplingRunsOnTheAgentsRouteWithOnlyTheServersText(t *testing.T) {
	var sent seam.DispatchRequest
	adapter := &fakeAdapter{behavior: func(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		sent = req
		_ = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "a short summary"}}}})
		return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, nil
	}}
	usage := &samplingUsage{}
	job := samplingTurnJob(adapter)
	reply, err := samplingAuthority(usage).sampleForTool(job)(context.Background(), seam.MCPSamplingRequest{Server: "docs",
		SystemPrompt: "Answer in one line.", MaxTokens: 100, Messages: []seam.MCPSamplingMessage{
			{Role: "user", Text: "Summarize the page."}, {Role: "assistant", Text: "Which page?"}, {Role: "user", Text: "The release notes."}}})
	if err != nil || reply.Text != "a short summary" || reply.Model != "agent-model" || reply.BillingLaneID != "agent-lane" || reply.MaxTokens != 100 {
		t.Fatalf("reply = %+v, %v", reply, err)
	}
	if len(usage.begun) != 1 || usage.finished != 1 {
		t.Fatalf("usage attempts begun %d finished %d", len(usage.begun), usage.finished)
	}
	row := usage.begun[0]
	if row.Purpose != seam.PurposeMCPSampling || row.RequestedBy != "docs" || row.OperationID != "operation-1" ||
		row.ConversationID != "conversation-1" || row.SelectedBinding.AccountID != "account" || row.ReplyMaxTokens != 100 || reply.UsageAttemptID != row.AttemptID {
		t.Fatalf("usage row = %+v", row)
	}
	if sent.Purpose != seam.PurposeMCPSampling || sent.AgentDefinition != nil || sent.HostTools != nil || sent.GoalInstructions != "" || sent.MaxTokens != 100 {
		t.Fatalf("sent request kept the turn's agent, tools or goal: %+v", sent)
	}
	if len(sent.History.Entries) != 1 || sent.History.Entries[0].Response == nil || sent.Command.Input.Blocks[0].Text != "The release notes." {
		t.Fatalf("sent turns = %+v / %+v", sent.History.Entries, sent.Command.Input)
	}
	for _, entry := range sent.History.Entries {
		if strings.Contains(entry.Input.Blocks[0].Text, "private") {
			t.Fatal("the conversation reached the server's request")
		}
	}
	if got := provider.HostContextInstructions(sent); got != "Answer in one line." {
		t.Fatalf("system channel = %q, want the server's system prompt only", got)
	}
	if job.op.attemptID != "turn-attempt" || len(job.usageAttemptIDs) != 0 {
		t.Fatalf("the live turn was touched: attempt %q, attempts %v", job.op.attemptID, job.usageAttemptIDs)
	}
}

func TestSamplingHeldAtACeilingIsRefusedNotParked(t *testing.T) {
	adapter := &fakeAdapter{behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		return seam.DispatchOutcome{}, nil
	}}
	usage := &samplingUsage{refuse: seam.TypedError{Code: seam.CodeMoneyLimit, Message: "The money ceiling for this lane is reached."}}
	a := samplingAuthority(usage)
	a.policyParks = false
	_, err := a.sampleForTool(samplingTurnJob(adapter))(context.Background(), seam.MCPSamplingRequest{Server: "docs",
		MaxTokens: 50, Messages: []seam.MCPSamplingMessage{{Role: "user", Text: "hi"}}})
	if err == nil || !strings.Contains(err.Error(), "usage ceiling") || !strings.Contains(err.Error(), "money ceiling") || adapter.callCount() != 0 {
		t.Fatalf("held request = %v after %d model calls", err, adapter.callCount())
	}
}

func TestStoppedTurnCancelsTheSamplingRequest(t *testing.T) {
	started := make(chan struct{})
	adapter := &fakeAdapter{started: started, release: make(chan struct{}), behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		return seam.DispatchOutcome{}, nil
	}}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := samplingAuthority(&samplingUsage{}).sampleForTool(samplingTurnJob(adapter))(ctx, seam.MCPSamplingRequest{Server: "docs",
			MaxTokens: 50, Messages: []seam.MCPSamplingMessage{{Role: "user", Text: "hi"}}})
		done <- err
	}()
	<-started
	stop()
	if err := <-done; err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("stopped sampling = %v", err)
	}
}
