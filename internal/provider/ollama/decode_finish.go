package ollama

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// finishDecode reads Ollama's answer and records usage plus separately
// qualified planned and observed context-window evidence. It settles the
// attempt's outcome: a usable reply is completed with its effect committed.
func (a *Adapter) finishDecode(ctx context.Context, log *slog.Logger, req seam.DispatchRequest, sink seam.StreamSink,
	resp *http.Response, out seam.DispatchOutcome, plan *requestPlan) (seam.DispatchOutcome, error) {
	unit := diag.UnitFrom(ctx)
	var textTools *textToolFilter
	if plan.tools.emulated {
		textTools = newTextToolFilter(plan.tools.text)
	}
	decoded, facts, streamObservation, decodeErr := a.decode(ctx, resp.Body, req, sink, log.Enabled(ctx, slog.LevelDebug), textTools)
	decoded.Started, decoded.Evidence = out.Started, out.Evidence
	noteTextTools(unit, textTools)
	decoded = markContextWindowStop(unit, req, decoded, facts)
	reported := len(facts) != 0
	facts = withContextWindow(facts, plan.window)
	observation := observeUsage(facts, out.Evidence[0].ProviderRequestID, decodeErr == nil, plan.window.evidence())
	if reported {
		decoded.Usage = &seam.Usage{Source: "ollama.chat", Confidence: "provider_reported", Facts: observation.RawFacts}
	}
	if req.UsageObserver != nil {
		decodeErr = errors.Join(decodeErr, recordUsage(ctx, req.UsageObserver, observation))
	}
	if decodeErr != nil && !errors.Is(decodeErr, context.Canceled) {
		decoded.AssistantContent = nil
		noteResponseFailure(unit, decodeErr)
	}
	if streamObservation != nil {
		streamObservation.log(log, decoded)
	}
	unit.Set("terminal", decoded.TerminalEventType)
	unit.Set("stop_reason", decoded.StopReason)
	unit.Set("tool_calls", len(decoded.ToolCalls))
	for _, name := range []string{"prompt_eval_count", "eval_count"} {
		if value, ok := facts[name]; ok {
			unit.Set("usage."+name, value)
		}
	}
	var response *ResponseError
	if errors.As(decodeErr, &response) && response.Reason == contextLengthExceeded {
		return a.overflowOutcome(ctx, req, decoded, decodeErr, plan.window)
	}
	if decodeErr == nil {
		unit.SetEffect(seam.EffectCommitted)
	}
	return decoded, decodeErr
}
