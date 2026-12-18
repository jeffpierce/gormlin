package anthropic

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// decode reads the final attempt's 2xx reply. The unit is in ctx, so the SSE
// codec counts frames and records its receipts on this attempt's event; the
// event is written once the reply and its usage observation are settled.
func (r *run) decode(ctx context.Context, unit *diag.Unit, resp *http.Response, wire []byte) (seam.DispatchOutcome, error) {
	defer resp.Body.Close()
	req := r.req
	requestID := resp.Header.Get("request-id")
	unit.Set("request_id", requestID)

	decodeCtx := ctx
	if req.UsageObserver != nil {
		decodeCtx = withUsageObserver(ctx, req.UsageObserver, requestID)
	}
	allowance := readAllowance(resp.Header)
	noteAllowance(unit, r.log, allowance, req.Binding.VendorModelID)
	decodeCtx = withAllowance(decodeCtx, allowance)
	decodeCtx = WithAssistantBinding(decodeCtx, req.Binding)
	decodeCtx = withAssistantRouteModel(decodeCtx, req.RouteModel)
	decodeCtx = withLogIdentity(decodeCtx, req.Command.OperationID, req.Command.TraceID)
	stop := unit.Stage("reply")
	result, err := r.a.streamCodec.Decode(decodeCtx, resp.Body, req.StreamID, r.sink)
	stop()
	if result.ThinkingDropped > 0 {
		*r.adjustments = append(*r.adjustments, seam.RequestAdjustment{Setting: "reasoning_replay", Decision: "dropped",
			Reason: "provider_dropped_replayed_thinking", Count: result.ThinkingDropped})
	}
	out := seam.DispatchOutcome{
		ProviderSession:  result.ProviderSession,
		AssistantContent: result.AssistantContent,
		Usage:            result.Usage,
		Evidence: []seam.Evidence{{
			Source:            "anthropic.messages",
			ProviderRequestID: requestID,
			ProviderStatus:    strconv.Itoa(resp.StatusCode),
			RedactionStatus:   "body_excluded",
		}},
		TerminalEventType: result.TerminalEventType,
		StopReason:        stopReasonFromWire(result.StopReason),
		ToolCalls:         seamToolCalls(result.ToolCalls),
	}
	unit.Set("terminal_event_type", string(result.TerminalEventType))
	unit.Set("stop_reason", result.StopReason)
	unit.Set("tool_calls", len(result.ToolCalls))
	noteServed(unit, req.Binding.VendorModelID, result.ServedModel, result.Usage)
	var observeErr error
	if req.UsageObserver != nil {
		reason := "complete"
		if isExpectedStreamCancellation(decodeCtx, err) {
			reason = "cancelled"
		} else if err != nil {
			reason = "stream_error"
		}
		observation := usageObservation(result.Usage, result.ProviderSession, requestID, reason, time.Now())
		observation.Allowance = allowance
		observeErr = req.UsageObserver.Observe(context.WithoutCancel(ctx), observation)
	}
	if err != nil {
		return out, decodeFailed(unit, decodeCtx, &out, err, observeErr, wire, requestID, req.Purpose)
	}
	if observeErr != nil {
		// The reply arrived; its usage record did not persist.
		unit.SetEffect(seam.EffectCommitted)
		return out, fmt.Errorf("anthropic: observe usage: %w", observeErr)
	}
	if result.StopReason != "" && stopReasonFromWire(result.StopReason) == seam.StopReasonEndTurn &&
		result.StopReason != "end_turn" && result.StopReason != "stop_sequence" {
		unit.Set("unrecognized_stop_reason_end_turn", boundedToken(result.StopReason))
	}
	unit.SetEffect(seam.EffectCommitted)
	return markContextWindowStop(unit, req, out, result.StopReason), nil
}
