package openai

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Adapter) stream(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, body io.Reader, out seam.DispatchOutcome) (seam.DispatchOutcome, error) {
	obs := obsFrom(ctx)
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	seq := int64(1)
	finished := false
	finishReason := ""
	refused := false
	textBuilder := strings.Builder{}
	toolParts := map[int]*streamTool{}
	var observedTier string
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "[DONE]" {
			finished = true
			obs.seen("[DONE]", true)
			break
		}
		var chunk struct {
			Error   json.RawMessage `json:"error"`
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					Refusal   string `json:"refusal"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				Finish string `json:"finish_reason"`
			} `json:"choices"`
			Usage       *usageWire `json:"usage"`
			ServiceTier string     `json:"service_tier"`
		}
		if json.Unmarshal([]byte(raw), &chunk) != nil {
			return out, obs.warn(errors.New("openai: invalid stream event"))
		}
		if chunk.Usage != nil {
			usage, err := usageView(chunk.Usage)
			if err != nil {
				return out, obs.warn(err)
			}
			out.Usage = withObservedServiceTier(usage, "openai.chat.completions", observedTier)
			if obs != nil {
				obs.chatUsageFinal = len(chunk.Choices) == 0 || chunk.Choices[0].Finish != ""
			}
			obs.seen("chunk.usage", true)
		}
		if chunk.ServiceTier != "" {
			observedTier = chunk.ServiceTier
			out.Usage = withObservedServiceTier(out.Usage, "openai.chat.completions", observedTier)
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			return failStream(req, sink, seq, parseStreamFailure("openai.chat.completions", "error", []byte(raw)), out)
		}
		if len(chunk.Choices) == 0 {
			if chunk.Usage == nil {
				return out, obs.warn(errors.New("openai: empty stream event"))
			}
			continue
		}
		obs.seen("chunk.choices", true)
		// A refusal is the model's reply: shown like text, named at the end.
		refused = refused || chunk.Choices[0].Delta.Refusal != ""
		text := chunk.Choices[0].Delta.Content + chunk.Choices[0].Delta.Refusal
		if text != "" {
			textBuilder.WriteString(text)
			delta := seam.TextContent(text)
			if err := sink.Emit(event(req, seq, seam.StreamContentDelta, &delta, false)); err != nil {
				return out, err
			}
			seq++
		}
		for _, part := range chunk.Choices[0].Delta.ToolCalls {
			obs.seen("chunk.tool_call_fragment", true)
			call := toolParts[part.Index]
			if call == nil {
				call = &streamTool{}
				toolParts[part.Index] = call
			}
			if part.ID != "" {
				call.id = part.ID
			}
			if part.Function.Name != "" {
				call.name += part.Function.Name
			}
			call.arguments += part.Function.Arguments
		}
		if chunk.Choices[0].Finish != "" {
			finished = true
			obs.seen("chunk.finish_reason:"+safeKind(chunk.Choices[0].Finish), true)
			finishReason = chunk.Choices[0].Finish
		}
	}
	if err := scanner.Err(); err != nil {
		return out, err
	}
	if !finished {
		return out, obs.warn(errors.New("openai: stream terminal lost"))
	}
	if reason := chatStopReason(finishReason, refused); reason != "" {
		return stopTurn(ctx, req, sink, seq, providerStop{source: "openai.chat.completions", reason: reason,
			visibleBytes: textBuilder.Len(), droppedToolCalls: len(toolParts), textMatched: true}, out)
	}
	indices := make([]int, 0, len(toolParts))
	for index := range toolParts {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	blocks := make([]seam.ContentBlock, 0, 1+len(indices))
	if textBuilder.Len() > 0 {
		blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: textBuilder.String()})
	}
	for _, index := range indices {
		part := toolParts[index]
		if part.id == "" || part.name == "" || !jsonObject([]byte(part.arguments)) {
			return out, obs.warn(errors.New("openai: invalid streamed tool call"))
		}
		id, source := seam.ToolCallIdentity(part.id)
		call := seam.ToolCall{ID: id, IDSource: source, Name: part.name, Arguments: json.RawMessage(part.arguments), Index: index}
		out.ToolCalls = append(out.ToolCalls, call)
		block := seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &call}
		blocks = append(blocks, block)
		content := seam.Content{Blocks: []seam.ContentBlock{block}}
		if err := sink.Emit(event(req, seq, seam.StreamToolStarted, &content, false)); err != nil {
			return out, err
		}
		seq++
	}
	if len(blocks) > 0 {
		out.AssistantContent = &seam.Content{Blocks: blocks}
	}
	if finishReason == "tool_calls" || len(out.ToolCalls) > 0 {
		out.StopReason = seam.StopReasonToolUse
	} else if finishReason == "length" {
		out.StopReason = seam.StopReasonMaxTokens
	} else {
		out.StopReason = seam.StopReasonEndTurn
	}
	out.TerminalEventType = seam.StreamMessageCompleted
	if err := sink.Emit(event(req, seq, seam.StreamMessageCompleted, nil, true)); err != nil {
		return out, err
	}
	return out, nil
}
