package openai

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func finishResponses(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, response responsesWire,
	out seam.DispatchOutcome, text *responsesText, emittedReasoning map[string]string, seq int64,
	images *responsesImages) (seam.DispatchOutcome, error) {
	obs := obsFrom(ctx)
	obs.completion(ctx, response)
	if response.ToolUsage != nil {
		images.toolUsage(response.ToolUsage.ImageGen)
	}
	usageErr := keepTerminalUsage(ctx, response, &out)
	if stop := responsesStopReason(response); stop != "" {
		if err := text.final(ctx, req, sink, &seq, response.Output); err != nil {
			return out, obs.warn(err)
		}
		if err := images.settle(ctx, sink, &seq, response.Output, stopCode(stop), "OpenAI stopped the reply ("+stop+") before the image was finished."); err != nil {
			return out, err
		}
		return finishResponsesStopped(ctx, req, sink, response, out, text.value(), seq, stop)
	}
	if response.Status != "completed" && !(response.Status == "incomplete" && isOutputCapReason(response.IncompleteDetails.Reason)) {
		if err := images.settle(ctx, sink, &seq, response.Output, statusCode(response.Status), "The response ended ("+statusCode(response.Status)+") before the image was finished."); err != nil {
			return out, err
		}
		raw, _ := json.Marshal(response)
		return failStream(req, sink, seq, parseStreamFailure("openai.responses", "response.failed", raw), out)
	}
	if err := text.final(ctx, req, sink, &seq, response.Output); err != nil {
		return out, obs.warn(err)
	}
	blocks := make([]seam.ContentBlock, 0, len(response.Output)+1)
	for index, item := range response.Output {
		switch item.Type {
		case "reasoning":
			block, err := responsesReasoningBlock(item.ID, item.EncryptedContent, item.Summary, req.Binding)
			if err != nil {
				return out, obs.warn(rejectResponse("reasoning_item_invalid", err.Error()))
			}
			streamed := ""
			if emittedReasoning != nil {
				streamed = emittedReasoning[item.ID]
				delete(emittedReasoning, item.ID)
			}
			if !strings.HasPrefix(block.Text, streamed) {
				return out, obs.warn(rejectResponse("streamed_reasoning_mismatch", "openai: streamed reasoning summary does not match completed response"))
			}
			if suffix := strings.TrimPrefix(block.Text, streamed); suffix != "" {
				delta := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockReasoning,
					Text: suffix, ProviderItemID: item.ID}}}
				if err := sink.Emit(event(req, seq, seam.StreamReasoningDelta, &delta, false)); err != nil {
					return out, err
				}
				seq++
			}
			blocks = append(blocks, block)
		case "message":
			var messageText strings.Builder
			for _, part := range item.Content {
				if part.Type == "output_text" {
					messageText.WriteString(part.Text)
				}
			}
			if messageText.Len() > 0 {
				blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: messageText.String(), ProviderItemID: item.ID})
			}
		case "function_call":
			if item.CallID == "" || item.Name == "" || !jsonObject([]byte(item.Arguments)) ||
				(req.Binding.RouteTypeID == SubscriptionRouteType && !validSubscriptionCall(ctx, item)) {
				return out, obs.warn(rejectResponse("function_call_invalid", "openai: invalid response function call"))
			}
			id, source := seam.ToolCallIdentity(item.CallID)
			call := seam.ToolCall{ID: id, IDSource: source, Name: item.Name, Arguments: json.RawMessage(item.Arguments), Index: index}
			out.ToolCalls = append(out.ToolCalls, call)
			blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &call})
			content := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &call}}}
			if err := sink.Emit(event(req, seq, seam.StreamToolStarted, &content, false)); err != nil {
				return out, err
			}
			seq++
		case "image_generation_call":
			if req.Binding.RouteTypeID == SubscriptionRouteType {
				return out, obs.warn(rejectResponse("unsupported_output", "openai: subscription returned unsupported image generation"))
			}
			block, err := images.record(ctx, sink, &seq, item)
			if err != nil {
				return out, err
			}
			blocks = append(blocks, block)
		}
	}
	if len(emittedReasoning) > 0 {
		return out, obs.warn(rejectResponse("streamed_reasoning_missing", "openai: streamed reasoning summary missing from completed response"))
	}
	_, err := images.abandon(ctx, sink, &seq, "missing_from_response", "The image call started but its image was not in the completed response.")
	if err != nil {
		return out, err
	}
	blocks = append(blocks, images.unrepresented(ctx, response.Output)...)
	if len(blocks) > 0 {
		out.AssistantContent = &seam.Content{Blocks: blocks}
	}
	if usageErr != nil {
		return out, obs.warn(rejectResponse("usage_invalid", usageErr.Error()))
	}
	if len(out.ToolCalls) > 0 {
		out.StopReason = seam.StopReasonToolUse
	} else if response.Status == "incomplete" {
		out.StopReason = seam.StopReasonMaxTokens
	} else {
		out.StopReason = seam.StopReasonEndTurn
	}
	if err := sink.Emit(event(req, seq, seam.StreamMessageCompleted, nil, true)); err != nil {
		return out, err
	}
	out.TerminalEventType = seam.StreamMessageCompleted
	return out, nil
}
