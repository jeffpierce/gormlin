package message

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// newTestSink builds a *sequencedSink over a fresh fakeSink and a minimal
// opState/SendCommand pair, exactly what dispatch.go builds before calling
// adapter.Dispatch.
func newTestSink() (*fakeSink, *sequencedSink) {
	fs := &fakeSink{}
	op := &opState{operationID: seam.NewOpaqueID(), traceID: seam.NewOpaqueID(), commandID: seam.NewOpaqueID()}
	cmd := seam.SendCommand{CommandID: op.commandID, MessageID: seam.NewOpaqueID()}
	wrapped := newSequencedSink(fs, seam.ConfigRevision{}, op, cmd, seam.NewOpaqueID())
	return fs, wrapped
}

// fullTierCtx carries the resolved tier a real dispatch freezes; a context
// without one is refused by the tool gate.
func fullTierCtx() context.Context {
	return tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
}

func TestRunToolLoopNoToolUseIsNoOp(t *testing.T) {
	_, wrapped := newTestSink()
	reg := tools.NewRegistry()

	initial := ToolLoopOutcome{StopReason: StopReasonEndTurn}
	out, parts, err := RunToolLoop(fullTierCtx(), ToolLoopParams{Sink: wrapped, Registry: reg}, initial)
	if err != nil {
		t.Fatalf("RunToolLoop returned err %v, want nil", err)
	}
	if len(parts) != 0 {
		t.Fatalf("parts = %v, want none (no tool_use, no round-trip)", parts)
	}
	if out.StopReason != StopReasonEndTurn {
		t.Fatalf("StopReason = %q, want unchanged %q", out.StopReason, StopReasonEndTurn)
	}
}

func TestRunToolLoopOneRoundTripAppendsPartsAndRedispatches(t *testing.T) {
	fs, wrapped := newTestSink()
	reg := tools.NewRegistry()
	tools.RegisterClock(reg)

	redispatchCalls := 0
	p := ToolLoopParams{
		Sink:     wrapped,
		Registry: reg,
		Redispatch: func(_ context.Context, parts []seam.ContentBlock) (ToolLoopOutcome, error) {
			redispatchCalls++
			if len(parts) != 2 {
				t.Fatalf("redispatch saw %d parts, want 2 (one tool_call, one tool_result)", len(parts))
			}
			return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
		},
	}
	initial := ToolLoopOutcome{
		StopReason: StopReasonToolUse,
		ToolCalls:  []tools.ToolCall{{ID: "call-1", Name: tools.ClockToolName}},
	}

	out, parts, err := RunToolLoop(fullTierCtx(), p, initial)
	if err != nil {
		t.Fatalf("RunToolLoop returned err %v", err)
	}
	if out.StopReason != StopReasonEndTurn {
		t.Fatalf("final StopReason = %q, want %q", out.StopReason, StopReasonEndTurn)
	}
	if redispatchCalls != 1 {
		t.Fatalf("redispatch called %d times, want 1", redispatchCalls)
	}
	if len(parts) != 2 {
		t.Fatalf("returned parts = %v, want 2", parts)
	}
	if parts[0].Type != seam.ContentBlockToolUse || parts[1].Type != seam.ContentBlockToolResult {
		t.Fatalf("part order = [%v, %v], want [tool_use, tool_result]", parts[0].Type, parts[1].Type)
	}

	_, stream, _, _ := fs.snapshot()
	if len(stream) != 2 {
		t.Fatalf("emitted %d stream events, want 2 (tool.started, tool.completed)", len(stream))
	}
	if stream[0].EventType != seam.StreamToolStarted {
		t.Fatalf("stream[0].EventType = %q, want %q", stream[0].EventType, seam.StreamToolStarted)
	}
	if stream[1].EventType != seam.StreamToolCompleted {
		t.Fatalf("stream[1].EventType = %q, want %q", stream[1].EventType, seam.StreamToolCompleted)
	}
	if stream[0].Sequence != 0 || stream[1].Sequence != 1 {
		t.Fatalf("sequences = [%d, %d], want [0, 1]", stream[0].Sequence, stream[1].Sequence)
	}
}

func TestRunToolLoopUnregisteredToolIsErrorResultNotDropped(t *testing.T) {
	fs, wrapped := newTestSink()
	reg := tools.NewRegistry() // clock NOT registered

	p := ToolLoopParams{
		Sink:     wrapped,
		Registry: reg,
		Redispatch: func(_ context.Context, parts []seam.ContentBlock) (ToolLoopOutcome, error) {
			return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
		},
	}
	initial := ToolLoopOutcome{
		StopReason: StopReasonToolUse,
		ToolCalls:  []tools.ToolCall{{ID: "call-1", Name: "does-not-exist"}},
	}

	_, parts, err := RunToolLoop(fullTierCtx(), p, initial)
	if err != nil {
		t.Fatalf("RunToolLoop returned err %v, want nil -- an unregistered tool is a result, not a dropped call", err)
	}
	if len(parts) != 2 {
		t.Fatalf("parts = %v, want 2 even for an unregistered tool", parts)
	}

	_, stream, _, _ := fs.snapshot()
	if !stream[1].Terminal && stream[1].UnderlyingCause == nil {
		t.Fatalf("tool.completed for an unregistered tool carries no UnderlyingCause: %+v", stream[1])
	}
}

// TestRunToolLoopHasNoIterationCap protects Jeff's 2026-09-24 ruling: there
// is no tool-round cap for 1.0. The former hardcoded 8-round limit killed
// real agentic turns mid-task; the loop must run well past it and end only
// when the provider stops requesting tools.
func TestRunToolLoopHasNoIterationCap(t *testing.T) {
	_, wrapped := newTestSink()
	reg := tools.NewRegistry()
	tools.RegisterClock(reg)

	const rounds = 64
	calls := 0
	p := ToolLoopParams{
		Sink:     wrapped,
		Registry: reg,
		Redispatch: func(_ context.Context, _ []seam.ContentBlock) (ToolLoopOutcome, error) {
			calls++
			if calls >= rounds {
				return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
			}
			return ToolLoopOutcome{
				StopReason: StopReasonToolUse,
				ToolCalls:  []tools.ToolCall{{ID: "again", Name: tools.ClockToolName}},
			}, nil
		},
	}
	initial := ToolLoopOutcome{
		StopReason: StopReasonToolUse,
		ToolCalls:  []tools.ToolCall{{ID: "call-1", Name: tools.ClockToolName}},
	}

	final, parts, err := RunToolLoop(fullTierCtx(), p, initial)
	if err != nil {
		t.Fatalf("RunToolLoop returned err %v after %d rounds, want nil (no iteration cap)", err, calls)
	}
	if final.StopReason != StopReasonEndTurn {
		t.Fatalf("final.StopReason = %q, want %q", final.StopReason, StopReasonEndTurn)
	}
	if calls != rounds {
		t.Fatalf("redispatch called %d times, want %d", calls, rounds)
	}
	if len(parts) != 2*rounds {
		t.Fatalf("len(parts) = %d, want %d (one tool_call + tool_result per round)", len(parts), 2*rounds)
	}
}

func TestRunToolLoopHonorsCancelBetweenIterations(t *testing.T) {
	_, wrapped := newTestSink()
	reg := tools.NewRegistry()
	tools.RegisterClock(reg)

	ctx, cancel := context.WithCancel(context.Background())
	redispatchCalls := 0
	p := ToolLoopParams{
		Sink:     wrapped,
		Registry: reg,
		Redispatch: func(_ context.Context, _ []seam.ContentBlock) (ToolLoopOutcome, error) {
			redispatchCalls++
			// Cancel lands after the first round-trip's redispatch, exactly
			// like Authority.Cancel firing between iterations. The next
			// iteration must observe it before doing any more work.
			cancel()
			return ToolLoopOutcome{
				StopReason: StopReasonToolUse,
				ToolCalls:  []tools.ToolCall{{ID: "again", Name: tools.ClockToolName}},
			}, nil
		},
	}
	initial := ToolLoopOutcome{
		StopReason: StopReasonToolUse,
		ToolCalls:  []tools.ToolCall{{ID: "call-1", Name: tools.ClockToolName}},
	}

	_, _, err := RunToolLoop(ctx, p, initial)
	if err == nil {
		t.Fatalf("RunToolLoop returned nil err, want a cancellation error")
	}
	typedErr, ok := err.(seam.TypedError)
	if !ok {
		t.Fatalf("err type = %T, want seam.TypedError", err)
	}
	if typedErr.Code != seam.CodeCancelled {
		t.Fatalf("err.Code = %q, want %q", typedErr.Code, seam.CodeCancelled)
	}
	if redispatchCalls != 1 {
		t.Fatalf("redispatch called %d times, want exactly 1 (cancel must stop the second iteration before it starts)", redispatchCalls)
	}
}

func TestRunToolLoopHandlerErrorBecomesErrorResult(t *testing.T) {
	_, wrapped := newTestSink()
	reg := tools.NewRegistry()
	reg.Register(tools.ToolDefinition{Name: "boom"}, func(context.Context, tools.ToolCall) (string, error) {
		return "", errors.New("handler failed")
	})

	p := ToolLoopParams{
		Sink:     wrapped,
		Registry: reg,
		Redispatch: func(_ context.Context, parts []seam.ContentBlock) (ToolLoopOutcome, error) {
			return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
		},
	}
	initial := ToolLoopOutcome{
		StopReason: StopReasonToolUse,
		ToolCalls:  []tools.ToolCall{{ID: "call-1", Name: "boom"}},
	}

	_, parts, err := RunToolLoop(fullTierCtx(), p, initial)
	if err != nil {
		t.Fatalf("RunToolLoop returned err %v, want nil", err)
	}
	if len(parts) != 2 {
		t.Fatalf("parts = %v, want 2", parts)
	}
	if parts[1].ToolResult == nil || !parts[1].ToolResult.IsError ||
		len(parts[1].ToolResult.Content.Blocks) != 1 || parts[1].ToolResult.Content.Blocks[0].Text != "handler failed" {
		t.Fatalf("tool_result part = %+v, want the handler's error text", parts[1])
	}
}

func TestRunToolLoopPerCallTimeout(t *testing.T) {
	_, wrapped := newTestSink()
	reg := tools.NewRegistry()
	reg.Register(tools.ToolDefinition{Name: "slow"}, func(ctx context.Context, _ tools.ToolCall) (string, error) {
		select {
		case <-time.After(200 * time.Millisecond):
			return "too slow", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})

	p := ToolLoopParams{
		Sink:        wrapped,
		Registry:    reg,
		CallTimeout: 10 * time.Millisecond,
		Redispatch: func(_ context.Context, _ []seam.ContentBlock) (ToolLoopOutcome, error) {
			return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
		},
	}
	initial := ToolLoopOutcome{
		StopReason: StopReasonToolUse,
		ToolCalls:  []tools.ToolCall{{ID: "call-1", Name: "slow"}},
	}

	_, parts, err := RunToolLoop(fullTierCtx(), p, initial)
	if err != nil {
		t.Fatalf("RunToolLoop returned err %v, want nil -- a timed-out call is an error result, not a dropped call", err)
	}
	if len(parts) != 2 || parts[1].ToolResult == nil || !parts[1].ToolResult.IsError ||
		len(parts[1].ToolResult.Content.Blocks) != 1 || parts[1].ToolResult.Content.Blocks[0].Text != context.DeadlineExceeded.Error() {
		t.Fatalf("tool_result part = %+v, want DeadlineExceeded text", parts[1])
	}
}
