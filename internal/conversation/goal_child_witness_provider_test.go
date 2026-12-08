package conversation_test

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

type witnessTarget struct{}

func (witnessTarget) ResolveGoalTarget(_ context.Context, principal, agent seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	return seam.GoalTarget{PrincipalID: principal, StandingAgentID: agent, Original: original, Current: original, ChainState: "original"}, nil
}

type witnessProvider struct {
	observe func(context.Context, seam.DispatchRequest) error
}

func (witnessProvider) BindingID() seam.OpaqueID { return "binding" }
func (p witnessProvider) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if err := p.observe(ctx, req); err != nil {
		return seam.DispatchOutcome{}, err
	}
	if err := req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	input, output, total := int64(10), int64(1), int64(11)
	err := req.UsageObserver.Observe(ctx, seam.UsageObservation{Source: "provider", SourceKey: "witness",
		Scope: "request_cumulative", Complete: true, EvidenceClass: "provider_reported", ObservedAt: time.Now().UTC(),
		Counters: seam.UsageCounters{InputTokens: &input, OutputTokens: &output, TotalTokens: &total}})
	if err != nil {
		return seam.DispatchOutcome{}, err
	}
	err = sink.Emit(seam.StreamEvent{EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
	reply := seam.TextContent("acknowledged")
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonEndTurn, AssistantContent: &reply}, err
}

type witnessCredential struct{}

func (witnessCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (witnessCredential) Generation() int64                       { return 1 }
func (witnessCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }

type witnessClassifier struct{}

func (witnessClassifier) Classify(ctx context.Context, e seam.ClassificationEvidence) seam.TypedError {
	return outcome.Classify(ctx, e)
}

type witnessSink struct{}

func (witnessSink) Accepted(seam.Accepted) error { return nil }
func (witnessSink) Emit(seam.StreamEvent) error  { return nil }
func (witnessSink) Result(seam.Result) error     { return nil }
func (witnessSink) Error(seam.ErrorEvent) error  { return nil }
