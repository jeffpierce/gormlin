package anthropic

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdjustingRequestCodec is a RequestCodec that also names each accepted
// setting the body does not carry as accepted (seam.RequestAdjustment). The
// adapter returns them on every outcome after encoding, so the receipt records
// what actually ran, not only what was accepted.
type AdjustingRequestCodec interface {
	EncodeBodyWithAdjustments(req seam.DispatchRequest) ([]byte, []seam.RequestAdjustment, error)
}

func wireThinkingReceipt(body []byte) (string, string, int) {
	var request struct {
		MaxTokens int `json:"max_tokens"`
		Thinking  *struct {
			Type   string `json:"type"`
			Budget int    `json:"budget_tokens"`
		} `json:"thinking"`
		Output *struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	}
	if json.Unmarshal(body, &request) != nil {
		return "unreadable", "unavailable", 0
	}
	effort := "omitted"
	if request.Output != nil {
		effort = request.Output.Effort
	}
	if request.Thinking == nil {
		return "omitted", effort, request.MaxTokens
	}
	value := request.Thinking.Type
	if request.Thinking.Budget > 0 {
		value += ":" + strconv.Itoa(request.Thinking.Budget)
	}
	return value, effort, request.MaxTokens
}

// noteBinding records which route and model this dispatch is bound to.
func noteBinding(unit *diag.Unit, req seam.DispatchRequest) {
	unit.Set("account_id", req.Binding.AccountID)
	unit.Set("route_instance_id", req.Binding.RouteInstanceID)
	unit.Set("route_generation", req.Binding.RouteGeneration)
	unit.Set("route_type_id", req.Binding.RouteTypeID)
	unit.Set("model", req.Binding.VendorModelID)
}

// noteRequest records what this attempt's body carried. The adjustments are
// one field (setting:decision:reason:sent, in order) so a long list cannot
// push other facts past the event's field cap.
func noteRequest(unit *diag.Unit, req seam.DispatchRequest, body []byte, adjustments []seam.RequestAdjustment) {
	wireThinking, wireEffort, wireOutputCap := wireThinkingReceipt(body)
	decision, cause := "dispatch_provider_request", "accepted_request_setting"
	if req.Purpose == ContextSummaryPurpose {
		decision, cause = "dispatch_context_summary", "thinking_off_or_lowest_valid_effort"
	}
	if req.ContextSummaryRetry {
		decision, cause = "retry_context_summary", "off_or_lowest_valid_effort"
	}
	unit.Set("decision", decision)
	unit.Set("decision_cause", cause)
	unit.Set("purpose", req.Purpose)
	unit.Set("requested_output_cap", req.MaxTokens)
	unit.Set("wire_output_cap", wireOutputCap)
	unit.Set("context_summary_retry", req.ContextSummaryRetry)
	unit.Set("wire_thinking", wireThinking)
	unit.Set("wire_effort", wireEffort)
	unit.Set("stream", req.Command.Stream)
	unit.Set("tool_count", countToolBlocks(req.Command.Input))
	unit.Set("body_bytes", len(body))
	wireTools, wireDeferred, wireNames := wireToolsReceipt(body)
	unit.Set("wire_tool_definitions", wireTools)
	unit.Set("wire_tools_deferred", wireDeferred)
	unit.Set("wire_tool_names", wireNames)
	systemBytes, toolBytes, deferredBytes, messageBytes := wireSectionBytes(body)
	unit.Set("wire_system_bytes", systemBytes)
	unit.Set("wire_tools_bytes", toolBytes)
	unit.Set("wire_deferred_tools_bytes", deferredBytes)
	unit.Set("wire_messages_bytes", messageBytes)
	if len(adjustments) == 0 {
		return
	}
	parts := make([]string, len(adjustments))
	for i, adjustment := range adjustments {
		parts[i] = adjustment.Setting + ":" + adjustment.Decision + ":" + adjustment.Reason + ":" + adjustment.Sent
	}
	unit.Set("request_adjustments", strings.Join(parts, ","))
}

func encodeBody(codec RequestCodec, req seam.DispatchRequest) ([]byte, []seam.RequestAdjustment, error) {
	if adjusting, ok := codec.(AdjustingRequestCodec); ok {
		return adjusting.EncodeBodyWithAdjustments(req)
	}
	body, err := codec.EncodeBody(req)
	return body, nil, err
}

// recoveryAdjustments names what the final attempt's documented recovery took
// away from the encoded request: a max_tokens lowered to the limit Anthropic
// stated, or replayed thinking stripped after a preserved-thinking rejection.
// Blocks a drop_block replay lost are counted from input_transformations.
func recoveryAdjustments(body, final []byte, applied sendPlan) []seam.RequestAdjustment {
	var out []seam.RequestAdjustment
	if applied.maxTokens > 0 {
		out = append(out, seam.RequestAdjustment{Setting: "max_tokens", Decision: "lowered",
			Reason: "output_limit_stated_by_anthropic", Requested: strconv.Itoa(wireInt(body, "max_tokens")),
			Sent: strconv.Itoa(applied.maxTokens)})
	}
	requestedThinking, _, _ := wireThinkingReceipt(body)
	sentThinking, _, _ := wireThinkingReceipt(final)
	if requestedThinking != sentThinking {
		decision := "lowered"
		if sentThinking == "omitted" {
			decision = "omitted"
		}
		out = append(out, seam.RequestAdjustment{Setting: "thinking", Decision: decision,
			Reason: "output_limit_stated_by_anthropic", Requested: requestedThinking, Sent: sentThinking})
	}
	if applied.strip && applied.stripped > 0 {
		out = append(out, seam.RequestAdjustment{Setting: "reasoning_replay", Decision: "dropped",
			Reason: "thinking_stripped_after_rejection", Count: applied.stripped})
	}
	return out
}
