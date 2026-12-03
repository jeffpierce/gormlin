package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// classifyTerminal turns adapter evidence into the terminal outcome and
// classifier phase. A stream without a terminal event is never success.
func classifyTerminal(terminalType seam.StreamEventType, dispatchErr error, ctxErr error) (seam.Outcome, seam.Phase) {
	var httpFailure interface{ Status() int }
	providerRejected := errors.As(dispatchErr, &httpFailure) && httpFailure.Status() >= 400 && httpFailure.Status() <= 599
	switch {
	case terminalType == seam.StreamMessageCompleted && dispatchErr == nil:
		return seam.OutcomeCompleted, seam.PhaseUnspecified
	case terminalType == seam.StreamMessageCancelled:
		return seam.OutcomeCancelled, seam.PhaseCancellation
	case terminalType == seam.StreamMessageFailed:
		return seam.OutcomeFailed, seam.PhaseProvider
	case ctxErr == context.Canceled:
		return seam.OutcomeCancelled, seam.PhaseCancellation
	case providerRejected:
		// An observed HTTP rejection is terminal provider evidence. No SSE
		// terminal frame is expected from the rejected request.
		return seam.OutcomeFailed, seam.PhaseProvider
	case terminalType == seam.StreamEventType(""):
		return seam.OutcomeInterrupted, seam.PhaseStream
	default:
		return seam.OutcomeFailed, seam.PhaseTransport
	}
}

func classifyDispatchTerminal(out seam.DispatchOutcome, dispatchErr error, ctxErr error, effectAttempted bool) (seam.Outcome, seam.Phase) {
	// A held summary can have paid earlier chunks even though this local
	// refusal happens before its next provider request. Keep those effects
	// attributed while reporting the actual validation failure.
	if ctxErr == nil && out.TerminalEventType == "" && isUnqualifiedSummaryBudget(dispatchErr) {
		return seam.OutcomeFailed, seam.PhaseValidation
	}
	var refusal seam.UsageEffectRefusal
	var typed seam.TypedError
	if errors.As(dispatchErr, &refusal) && refusal.NoEffectQualified() &&
		errors.As(dispatchErr, &typed) && typed.Code == seam.CodeCancelled {
		return seam.OutcomeCancelled, seam.PhaseCancellation
	}
	if dispatchErr != nil && ctxErr == nil && out.Started != nil && !*out.Started &&
		!effectAttempted && out.TerminalEventType == "" {
		return seam.OutcomeFailed, seam.PhaseValidation
	}
	return classifyTerminal(out.TerminalEventType, dispatchErr, ctxErr)
}

func preflightDispatchFailure(dispatchErr error, cause *seam.UnderlyingCause) seam.TypedError {
	var typed seam.TypedError
	if errors.As(dispatchErr, &typed) && typed.Code != "" && typed.Message != "" {
		// The adapter refused locally before its effect marker. Preserve its
		// redacted, typed explanation instead of inventing a lost stream.
		return typed
	}
	underlying := seam.UnderlyingCause{Source: "message.dispatch", Type: "adapter_preflight_refused"}
	if cause != nil {
		underlying = *cause
	}
	message := "The request could not be prepared for the selected model. No provider request was sent."
	if underlying.Reason != "" {
		// A named refusal: fixed wording per closed reason code, never the
		// cause text. An unregistered code still names itself (our own code,
		// not provider or transcript text) so the operator can act on it.
		if fixed, ok := outcome.RefusalMessage(underlying.Reason); ok {
			message = fixed
		} else {
			message += " Reason code: " + underlying.Reason + " (see the turn's unit.end record, unit_kind message.turn, field cause_reason)."
		}
	}
	return seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message:         message,
		UnderlyingCause: underlying}
}

// parkedSummarySentFailure is preflightDispatchFailure's typed failure for a
// restored turn whose parked summary request was sent, after which the summary
// failed with an untyped error. Its text says what happened: the preflight text
// says no provider request was sent, which is false here.
func parkedSummarySentFailure(err error, ctx context.Context) seam.TypedError {
	typed := preflightDispatchFailure(err, dispatchCause(err, ctx))
	typed.Message = "Gormlin resumed this held turn and sent its saved summary request to the provider, but the summary could not be completed, " +
		"so the conversation request was not sent. Your transcript and message are retained; send the message again to continue. " +
		"Summary provider attempts are recorded in Usage."
	return typed
}

func stamp(t *seam.Timing) {
	now := time.Now().UTC()
	t.TerminalAt = &now
}

// offsetSink shifts adapter-local sequence numbers onto the operation stream.
// When it feeds the operation stream directly (track), the shift is fixed at
// the attempt's first event rather than at construction, and moves past every
// host status event inserted since (a compaction card emitting while the
// request is prepared or the model streams); track.seqMu makes assigning the
// sequence and delivering the event one step against those host events.
type offsetSink struct {
	down   seam.StreamSink
	offset int64
	track  *sequencedSink
	synced bool
	extra  int64
}

// begin locks the stream's sequence assignment (when tracking) and brings the
// offset up to date for an event with the given adapter-local sequence.
func (s *offsetSink) begin(local int64) (unlock func()) {
	if s.track == nil {
		return func() {}
	}
	s.track.seqMu.Lock()
	if !s.synced {
		s.offset = nextSequence(s.track) - local
	} else {
		s.offset += s.track.hostInserted - s.extra
	}
	s.extra, s.synced = s.track.hostInserted, true
	return s.track.seqMu.Unlock
}

func (s *offsetSink) Emit(ev seam.StreamEvent) error {
	defer s.begin(ev.Sequence)()
	ev.Sequence += s.offset
	return s.down.Emit(ev)
}

// insertAt places a host status event between two provider-local events and
// shifts later events from this attempt by one stream sequence.
func (s *offsetSink) insertAt(localSequence int64, ev seam.StreamEvent) error {
	defer s.begin(localSequence)()
	ev.Sequence = localSequence + s.offset
	if err := s.down.Emit(ev); err != nil {
		return err
	}
	s.offset++
	return nil
}
