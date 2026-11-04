package message

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// streamedOutput counts the bytes of output a provider stream delivered
// (text, reasoning and tool-call arguments) while passing every event on. A
// request that ends before the provider's terminal usage is priced from it.
type streamedOutput struct {
	next  seam.StreamSink
	bytes atomic.Int64
}

// countStreamedOutput wraps sink; a nil sink stays nil so the adapter sees what
// the caller passed.
func countStreamedOutput(sink seam.StreamSink) (seam.StreamSink, *streamedOutput) {
	if sink == nil {
		return nil, &streamedOutput{}
	}
	counter := &streamedOutput{next: sink}
	return counter, counter
}

func (s *streamedOutput) Emit(ev seam.StreamEvent) error {
	if ev.EventType == seam.StreamContentDelta || ev.EventType == seam.StreamReasoningDelta {
		if ev.Delta != nil {
			for _, block := range ev.Delta.Blocks {
				s.bytes.Add(int64(len(block.Text)))
			}
		}
	}
	if ev.ToolEvent != nil && ev.EventType == seam.StreamToolStarted {
		s.bytes.Add(int64(len(ev.ToolEvent.Name) + len(ev.ToolEvent.Arguments)))
	}
	return s.next.Emit(ev)
}

// hostUsageEstimate is the host's measurement of a request that reached the
// provider, offered to the usage store for the case where the provider reports
// no usage. Input is the context authority's own estimate of the request it
// sent (contextplan.Estimate plus the host tool catalog); output is the
// streamed output. Native threads keep their own provider counters and are
// never estimated. Nil when the request never reached the provider.
func hostUsageEstimate(job *dispatchJob, req seam.DispatchRequest, result seam.DispatchOutcome, dispatchErr error,
	streamed *streamedOutput, preparingContext, effectAttempted bool) *seam.UsageHostEstimate {
	if !effectAttempted || req.Binding.ExecutionMode != seam.ExecutionModeOrdinary {
		return nil
	}
	input := contextplan.Estimate(req)
	if !preparingContext && result.HostToolsWithheld == nil {
		input += contextToolEstimate(job)
	}
	reason := seam.UsageEstimateNoUsage
	if errors.Is(dispatchErr, context.Canceled) || result.TerminalEventType == seam.StreamMessageCancelled {
		reason = seam.UsageEstimateCancelled
	}
	return &seam.UsageHostEstimate{Reason: reason, InputTokens: input,
		OutputTokens: contextplan.EstimateBytes(int(streamed.bytes.Load())),
		InputBasis:   seam.UsageEstimateBasisHostRequest, OutputBasis: seam.UsageEstimateBasisStreamedOutput}
}
