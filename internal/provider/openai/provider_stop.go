package openai

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A provider stop is a reply OpenAI ended on purpose before it was complete:
// the model refused (a refusal content part or refusal delta), OpenAI's content
// filter cut it off, or the reply came back incomplete for a reason other than
// the output-token limit. It ends the turn as a named failure, never a quiet
// end_turn: the text that did arrive stays visible (the host keeps it as
// partial work), the user sees which stop it was, and a Warn line carries the
// reason. The refused or filtered text itself never reaches a log.
const (
	stopRefusal       = "refusal"
	stopContentFilter = "content_filter"
)

type providerStop struct {
	source, reason   string
	visibleBytes     int // reply text (including refusal text) already in the transcript
	droppedToolCalls int // tool calls the stopped reply carried; never run
	textMatched      bool
}

// responsesStopReason names the stop on a final Responses object, or "" for an
// ordinary completion or a max_output_tokens truncation.
func responsesStopReason(response responsesWire) string {
	if response.Status != "completed" && response.Status != "incomplete" {
		return ""
	}
	for _, item := range response.Output {
		for _, part := range item.Content {
			if item.Type == "message" && part.Type == "refusal" {
				return stopRefusal
			}
		}
	}
	if response.Status != "incomplete" || isOutputCapReason(response.IncompleteDetails.Reason) {
		return ""
	}
	if reason := boundedCode(response.IncompleteDetails.Reason); reason != "" {
		return reason
	}
	return "incomplete_without_reason"
}

func isOutputCapReason(reason string) bool {
	switch reason {
	case "length", "max_tokens", "MAX_TOKENS", "max_output_tokens":
		return true
	}
	return false
}

// chatStopReason names the stop on a Chat Completions turn. The documented
// finish reasons other than content_filter keep their existing mapping; any
// other value is named rather than read as a finished reply.
func chatStopReason(finish string, refused bool) string {
	if refused {
		return stopRefusal
	}
	switch finish {
	case "", "stop", "length", "tool_calls", "function_call":
		return ""
	}
	if reason := boundedCode(finish); reason != "" {
		return reason
	}
	return "unrecognized_finish_reason"
}

// finishResponsesStopped delivers any reply text (output_text and refusal
// parts) the stream had not already shown, keeps the usage OpenAI reported,
// and ends the turn as a named stop.
func finishResponsesStopped(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, response responsesWire,
	out seam.DispatchOutcome, emitted string, seq int64, reason string) (seam.DispatchOutcome, error) {
	var text strings.Builder
	stop := providerStop{source: "openai.responses", reason: reason}
	for _, item := range response.Output {
		if item.Type == "function_call" {
			stop.droppedToolCalls++
		}
		for _, part := range item.Content {
			if item.Type == "message" && part.Type == "output_text" {
				text.WriteString(part.Text)
			} else if item.Type == "message" && part.Type == "refusal" {
				text.WriteString(part.Refusal)
			}
		}
	}
	suffix, matched := strings.CutPrefix(text.String(), emitted)
	stop.textMatched, stop.visibleBytes = matched, len(emitted)
	if matched && suffix != "" {
		delta := seam.TextContent(suffix)
		if err := sink.Emit(event(req, seq, seam.StreamContentDelta, &delta, false)); err != nil {
			return out, err
		}
		seq++
		stop.visibleBytes = text.Len()
	}
	if usage, err := responsesUsageView(response.Usage); err == nil {
		out.Usage = withObservedServiceTier(usage, "openai.responses", response.ServiceTier)
	}
	return stopTurn(ctx, req, sink, seq, stop, out)
}

// stopTurn records the named stop on the outcome, logs it at Warn with the
// operation's identity, and emits the failed terminal.
func stopTurn(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, seq int64, stop providerStop, out seam.DispatchOutcome) (seam.DispatchOutcome, error) {
	cause := seam.UnderlyingCause{Source: stop.source, Type: stop.reason, Message: "openai: provider stopped the reply: " + stop.reason}
	if len(out.Evidence) > 0 {
		cause.ProviderRequestID = out.Evidence[0].ProviderRequestID
		out.Evidence[0].ProviderErrorCode = stop.reason
	}
	typed := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationUserAction,
		Message:         outcome.ProviderStopMessage("OpenAI", stop.reason, stop.visibleBytes > 0, stop.droppedToolCalls),
		UnderlyingCause: cause}
	if obs := obsFrom(ctx); obs != nil {
		// Dispatch reads this to record the turn's usage as whole: the stream
		// reached OpenAI's real terminal, so its reported usage is complete.
		obs.providerStopped = stop.reason
		obs.log.InfoContext(ctx, "openai reply stopped by provider", "receipt", true, "decision_point", "terminal",
			"stop_reason", stop.reason, "source", stop.source, "request_id", cause.ProviderRequestID,
			"visible_text_bytes", stop.visibleBytes, "final_text_matches_stream", stop.textMatched,
			"tool_calls_not_run", stop.droppedToolCalls, "outcome", "failed", "error_code", typed.Code,
			"usage_present", out.Usage != nil, "events_seen", obs.totalEvents(), "elapsed_ms", obs.elapsedMS())
	}
	out.ToolCalls, out.AssistantContent = nil, nil
	out.StopReason = seam.StopReasonError
	out.Failure = &typed
	out.TerminalEventType = seam.StreamMessageFailed
	if err := sink.Emit(failureEvent(req, seq, cause)); err != nil {
		return out, err
	}
	return out, typed
}

// responsesHandled reports whether the streaming parser has a case for the
// type. refusal.done needs none: the final response carries the same text.
func responsesHandled(t string) bool {
	switch t {
	case "response.output_text.delta", "response.output_text.done", "response.content_part.added", "response.content_part.done",
		"response.reasoning_summary_text.delta", "response.refusal.delta",
		"response.refusal.done", "response.completed", "response.incomplete", "response.failed", "error":
		return true
	}
	return false
}
