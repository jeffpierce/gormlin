package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// single reads a non-streaming response. A 200 that carries only an error
// object, or no choices at all, is a typed failure, not an empty reply.
func (r *run) single(ctx context.Context, body io.Reader, out seam.DispatchOutcome) (seam.DispatchOutcome, error) {
	var resp wireReply
	if err := openai.DecodeBounded(body, &resp); err != nil {
		_ = r.sink.Emit(openai.NewStreamEvent(r.req, r.nextSeq(), seam.StreamMessageFailed, nil, true))
		return out, fmt.Errorf("openaicompat: invalid completion response: %w", err)
	}
	if resp.Model != "" {
		r.served = resp.Model
	}
	rep := newReply()
	if resp.Usage != nil {
		usage, err := usageView(resp.Usage)
		if err != nil {
			return out, err
		}
		out.Usage = usage
		rep.usage, r.usageSource, r.usageFinal = resp.Usage, "response_body", true
	}
	if resp.hasError() {
		return r.fail(ctx, readErrorObject(resp.Error).Status, readErrorObject(resp.Error), out, nil)
	}
	if len(resp.Choices) == 0 {
		r.repaired("ok_without_choices", 1)
		return r.fail(ctx, 0, errInfo{Type: "response_without_choices"}, out, nil)
	}
	choice := resp.Choices[0]
	if choice.FinishReason == "error" {
		return r.fail(ctx, 0, errInfo{Type: "finish_reason_error", Code: "error"}, out, nil)
	}
	message := choiceBody(choice.Message, choice.Delta)
	rep.finish = choice.FinishReason
	if err := r.apply(ctx, rep, message, true); err != nil {
		return out, err
	}
	r.flushRepairs(ctx, rep)
	return r.finishReply(ctx, rep, out)
}

// finishReply turns the accumulated reply into the outcome and the terminal.
func (r *run) finishReply(ctx context.Context, rep *reply, out seam.DispatchOutcome) (seam.DispatchOutcome, error) {
	usage, err := usageView(rep.usage)
	if err != nil {
		return out, err
	}
	out.Usage = usage
	r.finish = rep.finish
	if reason := openai.ChatStopReason(rep.finish, rep.refused); reason != "" {
		return r.stop(ctx, rep, reason, out)
	}
	calls, err := rep.tools.finish(ctx, r)
	if err != nil {
		_ = r.sink.Emit(openai.NewStreamEvent(r.req, r.nextSeq(), seam.StreamMessageFailed, nil, true))
		return out, err
	}
	var blocks []seam.ContentBlock
	if rep.reasoning.Len() > 0 {
		blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockReasoning, Text: rep.reasoning.String()})
	}
	if rep.text.Len() > 0 {
		blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: rep.text.String()})
	}
	for _, call := range calls {
		call := call
		out.ToolCalls = append(out.ToolCalls, call)
		block := seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &call}
		blocks = append(blocks, block)
		content := seam.Content{Blocks: []seam.ContentBlock{block}}
		if err := r.sink.Emit(openai.NewStreamEvent(r.req, r.nextSeq(), seam.StreamToolStarted, &content, false)); err != nil {
			return out, err
		}
	}
	if len(blocks) > 0 {
		out.AssistantContent = &seam.Content{Blocks: blocks}
	}
	switch {
	case rep.finish == "tool_calls" || len(calls) > 0:
		out.StopReason = seam.StopReasonToolUse
	case rep.finish == "length":
		out.StopReason = seam.StopReasonMaxTokens
	default:
		out.StopReason = seam.StopReasonEndTurn
	}
	out.TerminalEventType = seam.StreamMessageCompleted
	if err := r.sink.Emit(openai.NewStreamEvent(r.req, r.nextSeq(), seam.StreamMessageCompleted, nil, true)); err != nil {
		return out, err
	}
	return out, nil
}

// stop ends the turn as a named failure when the host ended the reply on
// purpose (refusal, content filter, an unrecognised finish reason).
func (r *run) stop(ctx context.Context, rep *reply, reason string, out seam.DispatchOutcome) (seam.DispatchOutcome, error) {
	cause := seam.UnderlyingCause{Source: source, Type: reason, ProviderRequestID: r.requestID,
		Message: "openaicompat: host stopped the reply: " + reason}
	typed := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation:    seam.PresentationUserAction,
		Message:         outcome.ProviderStopMessage(r.a.name(), reason, rep.text.Len() > 0, rep.tools.count()),
		UnderlyingCause: cause}
	// The host answered and ended the reply on purpose. A safety stop
	// (refusal, content filter) is the host refusing this reply, as Anthropic's
	// stop_reason "refusal" is; any other named stop completed the attempt and
	// the turn's failure is the typed error. The cause stays on the event.
	if safetyStop(reason) {
		r.u.SetOutcome(seam.UnitOutcomeRefused)
	} else {
		r.u.SetOutcome(seam.UnitOutcomeCompleted)
	}
	r.u.SetEffect(seam.EffectCommitted)
	r.setCause(provider.DurableCause(typed))
	r.u.Set("host_stop_reason", reason)
	r.u.Set("visible_text_bytes", rep.text.Len())
	r.u.Set("tool_calls_not_run", rep.tools.count())
	out.ToolCalls, out.AssistantContent = nil, nil
	out.StopReason = seam.StopReasonError
	out.Failure = &typed
	out.TerminalEventType = seam.StreamMessageFailed
	if err := r.sink.Emit(openai.NewFailureEvent(r.req, r.nextSeq(), cause)); err != nil {
		return out, errors.Join(typed, err)
	}
	return out, typed
}

// safetyStop reports a finish reason that is the host's safety system
// refusing the reply.
func safetyStop(reason string) bool { return reason == "refusal" || reason == "content_filter" }

// completed records the settled reply on the attempt's event. dispatchErr is
// the attempt's own error and usageErr the usage write's: the write failure is
// kept on the event's cause whether or not the provider already named the
// attempt's outcome and cause (provider.UsageWriteCause), because it is a
// separate durable write that failed.
func (r *run) completed(out seam.DispatchOutcome, dispatchErr, usageErr error) {
	err := errors.Join(dispatchErr, usageErr)
	if usageErr != nil {
		r.u.Set("usage_observation_error", provider.UsageWriteFact(usageErr))
		r.u.MarkOperatorActionable() // a usage record was lost; nothing retries it
		r.setCause(provider.UsageWriteCause(r.cause, dispatchErr, usageErr))
	}
	noteServedModel(r.u, r.a.binding.VendorModelID, r.served)
	r.u.Set("finish_reason", r.finish)
	r.u.Set("usage_source", firstText(r.usageSource, "none"))
	r.u.Set("terminal", string(out.TerminalEventType))
	r.u.Set("stop_reason", string(out.StopReason))
	r.u.Set("tool_calls", len(out.ToolCalls))
	r.u.Set("reasoning_bytes_not_replayed", r.reasoningBytes)
	if err == nil && out.TerminalEventType == seam.StreamMessageCompleted {
		r.u.SetEffect(seam.EffectCommitted)
	}
	if out.Usage != nil {
		var facts map[string]any
		if json.Unmarshal(out.Usage.Facts, &facts) == nil {
			for _, key := range []string{"prompt_tokens", "completion_tokens", "total_tokens", "reasoning_tokens", "cached_tokens", "host_reported_cost"} {
				if v, ok := facts[key]; ok {
					r.u.Set(key, v)
				}
			}
		}
	}
}

func sinceMS(t time.Time) int64 { return time.Since(t).Milliseconds() }

// A refusal-only message is present, just like text, reasoning, or tools.
func choiceBody(message, fragment delta) delta {
	if message.Content != "" || message.Refusal != "" || len(message.ToolCalls) != 0 || message.Reasoning != "" || message.ReasoningContent != "" {
		return message
	}
	return fragment
}
