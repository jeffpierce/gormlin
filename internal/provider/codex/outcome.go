package codex

import (
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func observedNativeTerminal(out seam.DispatchOutcome) bool {
	for _, e := range out.Evidence {
		if e.Source == "codex.app-server" && (e.ProviderStatus == "turn/completed:completed" || e.ProviderStatus == "turn/completed:interrupted" || e.ProviderStatus == "turn/completed:failed") {
			return true
		}
	}
	return false
}

// emit fills exactly the fields a seam.ProviderAdapter owns on a StreamEvent
// (ports.go:64-70; the sequencing/envelope wrapper owns the rest, per
// internal/message/sink.go's sequencedSink) and advances seq only once the
// send succeeds, so a failed Emit never desyncs this adapter's sequence
// counter from what the caller actually accepted.
func (a *Adapter) emit(sink seam.StreamSink, seq *int64, messageID seam.OpaqueID, eventType seam.StreamEventType,
	delta *seam.Content, providerItemID *string, terminal bool, cause *seam.UnderlyingCause) error {

	ev := seam.StreamEvent{
		Sequence:        *seq,
		EventType:       eventType,
		MessageID:       messageID,
		Delta:           delta,
		ProviderItemID:  providerItemID,
		Terminal:        terminal,
		UnderlyingCause: cause,
	}
	if err := sink.Emit(ev); err != nil {
		return err
	}
	*seq++
	return nil
}

func (a *Adapter) emitWithPhase(sink seam.StreamSink, seq *int64, messageID seam.OpaqueID, eventType seam.StreamEventType,
	delta *seam.Content, providerItemID *string, phase *string) error {
	ev := seam.StreamEvent{Sequence: *seq, EventType: eventType, MessageID: messageID, Delta: delta,
		ProviderItemID: providerItemID, ProviderPhase: phase}
	if err := sink.Emit(ev); err != nil {
		return err
	}
	*seq++
	return nil
}

// transportFailure reports a Dial/Do failure that is not a schema mismatch —
// the child process or pipe itself failed, which is ERR-ROUTE-UNAVAILABLE
// territory for the classifier, not ERR-PROTOCOL-UNQUALIFIED. It cannot
// frame a terminal stream event because no sink call preceded it in every
// caller (Dial/initialize can fail before the message.started event exists);
// dispatch.go's classifyTerminal treats a zero TerminalEventType plus a
// non-nil error as the terminal-framing-lost path, which is the honest
// outcome here.
func (a *Adapter) transportFailure(session *seam.ProviderSession, kind string, cause error) (seam.DispatchOutcome, error) {
	return seam.DispatchOutcome{
		ProviderSession: session,
		Evidence: []seam.Evidence{{
			Source: "codex.app-server", ProviderStatus: "transport_error:" + kind, RedactionStatus: "redacted",
		}},
	}, fmt.Errorf("codex: %s: %w", kind, cause)
}

// protocolFailure reports a schema/handshake mismatch: the app-server sent
// something this adapter's unproven schema does not recognize (doc.go:9-10).
// When seq is non-nil (message.started has already been framed), it also
// emits the message.failed terminal event so the stream never ends without
// terminal framing.
func (a *Adapter) protocolFailure(session *seam.ProviderSession, sink seam.StreamSink, seq *int64, messageID seam.OpaqueID, kind string, cause error) (seam.DispatchOutcome, error) {
	terminal := seam.StreamEventType("")
	uc := seam.UnderlyingCause{Source: "internal/provider/codex", Type: "protocol_unqualified", Message: cause.Error()}
	var typed *seam.TypedError
	if kind == hostMCPIntentUnjoined {
		uc.Type = kind
		typed = &seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseProvider,
			Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
			Presentation: seam.PresentationOperatorAttention, Message: hostMCPIntentUnjoinedMessage, UnderlyingCause: uc}
	}
	if seq != nil {
		if emitErr := a.emit(sink, seq, messageID, seam.StreamMessageFailed, nil, nil, true, &uc); emitErr != nil {
			a.log.Error("codex: failed to emit protocol-failure terminal event", "err", emitErr, "effect", "stream may end without terminal framing")
		} else {
			terminal = seam.StreamMessageFailed
		}
	}
	return seam.DispatchOutcome{
		ProviderSession: session,
		Failure:         typed,
		Evidence: []seam.Evidence{{
			Source: "codex.app-server", ProviderStatus: "protocol_unqualified:" + kind, RedactionStatus: "redacted",
		}},
		TerminalEventType: terminal,
	}, fmt.Errorf("codex: %s: %w", kind, cause)
}
