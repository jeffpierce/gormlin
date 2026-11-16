package mcpclient

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A server may ask Gormlin to run a model for it (sampling). The agent's own
// route pays (tools.ExecutionContext.Sample, on the turn whose tool call the
// server is serving); consent follows the conversation's access tier
// (sampling_consent.go). The server's messages and system prompt are
// untrusted: they go to the model as that request only, and the reply goes
// back to the server only, with a one-line note in the call's result.
// Both paths, a server's own request and an input round, answer through
// sample; only how a refusal travels differs, as the protocol defines.

// Bounds on what a server may ask the model to read.
const (
	maxSamplingMessages     = 64
	maxSamplingTextBytes    = 256 << 10
	maxSamplingSystemPrompt = 32 << 10
)

func (r *serverRequests) sample(corr *correlation, receipt *requestReceipt, params *mcp.CreateMessageWithToolsParams) (*mcp.CreateMessageWithToolsResult, error) {
	execution := corr.call.execution
	refuse := func(cause, sentence string, extra ...any) (*mcp.CreateMessageWithToolsResult, error) {
		outcome := "refused"
		if corr.ctx.Err() != nil {
			outcome, cause = "cancelled", "turn_stopped"
		}
		receipt.finish(outcome, cause, extra...)
		// If the server then fails the call, its result says why.
		corr.call.refuse(sentence)
		return nil, errors.New(sentence)
	}
	if execution.Sample == nil {
		return refuse("no_agent_model", "This tool call has no agent model to run the server's request with.")
	}
	in, cause, sentence := samplingInput(r.server, params)
	if cause != "" {
		return refuse(cause, sentence)
	}
	hintIgnored := modelHintIgnored(params.ModelPreferences, execution.Model)
	contextIgnored := params.IncludeContext != "" && params.IncludeContext != "none"
	receipt.detail("mcp client sampling shape", "messages", len(in.Messages), "max_tokens", in.MaxTokens,
		"system_prompt", in.SystemPrompt != "", "hint_ignored", hintIgnored, "context_ignored", contextIgnored)
	allowed, decision, why := r.consentFor(corr, receipt, in)
	if !allowed {
		return refuse("consent_"+decision, "The person did not allow this server to run the agent's model ("+why+").", "consent", decision, "consent_why", why)
	}
	reply, err := execution.Sample(corr.ctx, in)
	if err != nil {
		return refuse("model_request_failed", err.Error(), "consent", decision, "consent_why", why,
			"usage_attempt_id", reply.UsageAttemptID, "model", reply.Model, "lane", reply.BillingLaneID)
	}
	receipt.finish("answered", "", "consent", decision, "consent_why", why, "model", reply.Model, "lane", reply.BillingLaneID,
		"usage_attempt_id", reply.UsageAttemptID, "max_tokens", reply.MaxTokens,
		"tokens_in_estimate", reply.InputTokensEstimate, "tokens_out_estimate", reply.OutputTokensEstimate,
		"hint_ignored", hintIgnored, "context_ignored", contextIgnored)
	note := fmt.Sprintf("Gormlin note: the MCP server %q ran this conversation's model (%s) once; its reply went to the server only.", r.server, reply.Model)
	if hintIgnored {
		note += " The server asked for another model; the conversation's own model was used."
	}
	corr.call.note(note)
	return &mcp.CreateMessageWithToolsResult{Content: []mcp.Content{&mcp.TextContent{Text: reply.Text}}, Model: reply.Model,
		Role: "assistant", StopReason: samplingStopReason(reply.StopReason)}, nil
}

// samplingInput reads the server's request: text only, no tools, bounded.
func samplingInput(server string, params *mcp.CreateMessageWithToolsParams) (seam.MCPSamplingRequest, string, string) {
	in := seam.MCPSamplingRequest{Server: server, SystemPrompt: params.SystemPrompt, MaxTokens: params.MaxTokens}
	if len(params.Tools) > 0 || params.ToolChoice != nil {
		return in, "tools_not_offered", "Gormlin does not give a server's request tools to use."
	}
	if len(params.Messages) == 0 || len(params.Messages) > maxSamplingMessages {
		return in, "message_count_over_bound", fmt.Sprintf("A server's request may carry 1 to %d messages.", maxSamplingMessages)
	}
	if len(params.SystemPrompt) > maxSamplingSystemPrompt || !utf8.ValidString(params.SystemPrompt) {
		return in, "system_prompt_over_bound", "The server's system prompt is too long or not text."
	}
	total := len(params.SystemPrompt)
	for _, message := range params.Messages {
		if message == nil {
			return in, "empty_message", "The server sent an empty message."
		}
		var text strings.Builder
		for _, content := range message.Content {
			block, ok := content.(*mcp.TextContent)
			if !ok {
				return in, "content_not_text", "Gormlin passes only text from a server to the model."
			}
			text.WriteString(block.Text)
		}
		total += text.Len()
		in.Messages = append(in.Messages, seam.MCPSamplingMessage{Role: string(message.Role), Text: text.String()})
	}
	if total > maxSamplingTextBytes {
		return in, "text_over_bound", "The server's request is longer than Gormlin passes to a model."
	}
	return in, "", ""
}

// modelHintIgnored is true when the server named models and the route's own
// model is none of them: the conversation's model runs regardless.
func modelHintIgnored(preferences *mcp.ModelPreferences, model string) bool {
	if preferences == nil || len(preferences.Hints) == 0 {
		return false
	}
	for _, hint := range preferences.Hints {
		if hint != nil && hint.Name != "" && strings.Contains(strings.ToLower(model), strings.ToLower(hint.Name)) {
			return false
		}
	}
	return true
}

func samplingStopReason(reason seam.StopReason) string {
	switch reason {
	case seam.StopReasonEndTurn:
		return "endTurn"
	case seam.StopReasonMaxTokens:
		return "maxTokens"
	}
	return ""
}

// asWithTools gives an input round's plain sampling request the one shape.
func asWithTools(params *mcp.CreateMessageParams) *mcp.CreateMessageWithToolsParams {
	out := &mcp.CreateMessageWithToolsParams{Meta: params.Meta, IncludeContext: params.IncludeContext, MaxTokens: params.MaxTokens,
		Metadata: params.Metadata, ModelPreferences: params.ModelPreferences, StopSequences: params.StopSequences,
		SystemPrompt: params.SystemPrompt, Temperature: params.Temperature}
	for _, message := range params.Messages {
		if message != nil {
			out.Messages = append(out.Messages, &mcp.SamplingMessageV2{Content: []mcp.Content{message.Content}, Role: message.Role})
		}
	}
	return out
}
