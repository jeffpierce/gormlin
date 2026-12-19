package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"io"
)

func (a *Adapter) single(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, body io.Reader, out seam.DispatchOutcome) (seam.DispatchOutcome, error) {
	var response struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				Refusal   string `json:"refusal"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			Finish string `json:"finish_reason"`
		} `json:"choices"`
		Usage       *usageWire `json:"usage"`
		ServiceTier string     `json:"service_tier"`
	}
	if err := decodeBounded(body, &response); err != nil {
		_ = sink.Emit(event(req, 1, seam.StreamMessageFailed, nil, true))
		return out, fmt.Errorf("openai: invalid completion response: %w", err)
	}
	usage, err := usageView(response.Usage)
	if err != nil {
		_ = sink.Emit(event(req, 1, seam.StreamMessageFailed, nil, true))
		return out, err
	}
	out.Usage = withObservedServiceTier(usage, "openai.chat.completions", response.ServiceTier)
	if obs := obsFrom(ctx); obs != nil {
		obs.chatUsageFinal = response.Usage != nil
	}
	if len(response.Error) > 0 && string(response.Error) != "null" {
		raw, _ := json.Marshal(response.Error)
		return failStream(req, sink, 1, parseStreamFailure("openai.chat.completions", "error", raw), out)
	}
	if len(response.Choices) == 0 {
		return failStream(req, sink, 1, parseStreamFailure("openai.chat.completions", "unparsed_error_event", nil), out)
	}
	choice := response.Choices[0]
	seq := int64(1)
	var blocks []seam.ContentBlock
	if reply := choice.Message.Content + choice.Message.Refusal; reply != "" {
		seq++
		text := seam.TextContent(reply)
		if err := sink.Emit(event(req, seq-1, seam.StreamContentDelta, &text, false)); err != nil {
			return out, err
		}
		blocks = append(blocks, text.Blocks...)
	}
	if reason := chatStopReason(choice.Finish, choice.Message.Refusal != ""); reason != "" {
		return stopTurn(ctx, req, sink, seq, providerStop{source: "openai.chat.completions", reason: reason,
			visibleBytes: len(choice.Message.Content + choice.Message.Refusal), droppedToolCalls: len(choice.Message.ToolCalls), textMatched: true}, out)
	}
	for index, call := range choice.Message.ToolCalls {
		if call.ID == "" || call.Function.Name == "" || !jsonObject([]byte(call.Function.Arguments)) {
			_ = sink.Emit(event(req, seq, seam.StreamMessageFailed, nil, true))
			return out, errors.New("openai: invalid tool call response")
		}
		id, source := seam.ToolCallIdentity(call.ID)
		out.ToolCalls = append(out.ToolCalls, seam.ToolCall{ID: id, IDSource: source, Name: call.Function.Name, Arguments: json.RawMessage(call.Function.Arguments), Index: index})
	}
	if len(out.ToolCalls) > 0 {
		for _, call := range out.ToolCalls {
			block := seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &call}
			blocks = append(blocks, block)
			content := seam.Content{Blocks: []seam.ContentBlock{block}}
			if err := sink.Emit(event(req, seq, seam.StreamToolStarted, &content, false)); err != nil {
				return out, err
			}
			seq++
		}
	}
	if len(blocks) > 0 {
		out.AssistantContent = &seam.Content{Blocks: blocks}
	}
	terminal := event(req, seq, seam.StreamMessageCompleted, nil, true)
	if len(out.ToolCalls) > 0 || choice.Finish == "tool_calls" {
		out.StopReason = seam.StopReasonToolUse
	} else if choice.Finish == "length" {
		out.StopReason = seam.StopReasonMaxTokens
	} else {
		out.StopReason = seam.StopReasonEndTurn
	}
	out.TerminalEventType = seam.StreamMessageCompleted
	if err := sink.Emit(terminal); err != nil {
		return out, err
	}
	return out, nil
}
