package openai

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type responsesUsage struct {
	InputTokens  *int64 `json:"input_tokens"`
	OutputTokens *int64 `json:"output_tokens"`
	TotalTokens  *int64 `json:"total_tokens"`
	InputDetails struct {
		CachedTokens     *int64 `json:"cached_tokens"`
		CacheWriteTokens *int64 `json:"cache_write_tokens"`
	} `json:"input_tokens_details"`
	OutputDetails struct {
		ReasoningTokens *int64 `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
}

type responsesWire struct {
	Status      string `json:"status"`
	ServiceTier string `json:"service_tier"`
	Error       *struct {
		Code    string `json:"code"`
		Type    string `json:"type"`
		Param   string `json:"param"`
		Message string `json:"message"`
	} `json:"error"`
	IncompleteDetails struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Output []responsesOutputItem `json:"output"`
	Usage  *responsesUsage       `json:"usage"`
	// ToolUsage is "usage reported by hosted tools, separate from base model
	// usage" (Responses API reference, read 2026-11-10).
	ToolUsage *struct {
		ImageGen *responsesImageGenUsage `json:"image_gen"`
	} `json:"tool_usage"`
}

// responsesImageGenUsage is tool_usage.image_gen: token counts summed across
// the response's image generation calls. The reference says output details
// and cached input counts can be omitted, and an omitted cache count means
// cache usage is unknown.
type responsesImageGenUsage struct {
	InputTokens  *int64 `json:"input_tokens"`
	InputDetails *struct {
		ImageTokens *int64 `json:"image_tokens"`
		TextTokens  *int64 `json:"text_tokens"`
	} `json:"input_tokens_details"`
	CachedDetails *struct {
		CachedImageTokens *int64 `json:"cached_image_tokens"`
		CachedTextTokens  *int64 `json:"cached_text_tokens"`
	} `json:"cached_tokens_details"`
	OutputTokens  *int64 `json:"output_tokens"`
	OutputDetails *struct {
		ImageTokens *int64 `json:"image_tokens"`
	} `json:"output_tokens_details"`
}

type responsesOutputItem struct {
	ID               string `json:"id"`
	Type             string `json:"type"`
	CallID           string `json:"call_id"`
	Namespace        string `json:"namespace"`
	Name             string `json:"name"`
	Arguments        string `json:"arguments"`
	EncryptedContent string `json:"encrypted_content"`
	Summary          []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"summary"`
	Content []responsesContentPart `json:"content"`
	imageCallFields
}

type responsesContentPart struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Refusal string `json:"refusal"`
}

// maxResponsesEventBytes bounds one SSE line or a non-stream body. A terminal
// response repeats each generated image's base64 result, so it is far above
// the text-only bound.
const maxResponsesEventBytes = 64 << 20

func (a *Adapter) responses(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, body io.Reader, out seam.DispatchOutcome) (seam.DispatchOutcome, error) {
	obs := obsFrom(ctx)
	images := newResponsesImages(req)
	obs.trackImages(images)
	if !req.Command.Stream && req.Binding.RouteTypeID != SubscriptionRouteType {
		var response responsesWire
		if err := decodeBoundedSize(body, &response, maxResponsesEventBytes); err != nil {
			return out, obs.warn(err)
		}
		obs.seen("(non-stream response)", true)
		return finishResponses(ctx, req, sink, response, out, newResponsesText(), nil, 1, images)
	}
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 4096), maxResponsesEventBytes)
	var response *responsesWire
	terminal := ""
	text := newResponsesText()
	emittedReasoning := make(map[string]string)
	seq := int64(1)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "[DONE]" {
			break
		}
		var chunk struct {
			Type         string                `json:"type"`
			Delta        string                `json:"delta"`
			Text         string                `json:"text"`
			ItemID       string                `json:"item_id"`
			ContentIndex *int                  `json:"content_index"`
			Part         *responsesContentPart `json:"part"`
			Item         responsesOutputItem   `json:"item"`
			Response     json.RawMessage       `json:"response"`
		}
		if json.Unmarshal([]byte(raw), &chunk) != nil {
			return out, obs.warn(errors.New("openai: invalid responses event"))
		}
		if req.Binding.RouteTypeID == SubscriptionRouteType && terminal != "" {
			return out, obs.warn(errors.New("openai: event after subscription terminal"))
		}
		obs.seen(chunk.Type, responsesHandled(chunk.Type) || imageEventType(chunk.Type))
		if imageEventType(chunk.Type) {
			if err := images.event(ctx, sink, &seq, chunk.Type, []byte(raw)); err != nil {
				return out, err
			}
			if chunk.Type == "response.output_item.done" && chunk.Item.Type == "message" {
				if err := text.itemDone(ctx, req, sink, &seq, chunk.Item, "response.output_item.done"); err != nil {
					return out, obs.warn(err)
				}
			}
			continue
		}
		switch chunk.Type {
		case "response.output_text.delta":
			key := responseTextPartKey(chunk.ItemID, chunk.ContentIndex)
			if chunk.ItemID == "" {
				key = unidentifiedOutputTextKey
			}
			if err := text.delta(req, sink, &seq, key, chunk.Delta); err != nil {
				return out, err
			}
		case "response.refusal.delta":
			// A refusal is the model's reply: it streams like text so the user
			// sees it, and finishResponses names the stop.
			if err := text.delta(req, sink, &seq, "", chunk.Delta); err != nil {
				return out, err
			}
		case "response.output_text.done":
			if err := text.done(ctx, req, sink, &seq, chunk.ItemID, chunk.ContentIndex, chunk.Text, chunk.Type); err != nil {
				return out, obs.warn(err)
			}
		case "response.content_part.added":
			// The provider announces a part before it contains final text.
		case "response.content_part.done":
			if chunk.Part != nil && chunk.Part.Type == "output_text" {
				if err := text.done(ctx, req, sink, &seq, chunk.ItemID, chunk.ContentIndex, chunk.Part.Text, chunk.Type); err != nil {
					return out, obs.warn(err)
				}
			}
		case "response.reasoning_summary_text.delta":
			if chunk.Delta != "" {
				if chunk.ItemID == "" {
					return out, obs.warn(errors.New("openai: reasoning summary delta has no item id"))
				}
				emittedReasoning[chunk.ItemID] += chunk.Delta
				delta := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockReasoning,
					Text: chunk.Delta, ProviderItemID: chunk.ItemID}}}
				if err := sink.Emit(event(req, seq, seam.StreamReasoningDelta, &delta, false)); err != nil {
					return out, err
				}
				seq++
			}
		case "response.completed", "response.incomplete":
			terminal = chunk.Type
			var final responsesWire
			if len(chunk.Response) == 0 || json.Unmarshal(chunk.Response, &final) != nil {
				return out, obs.warn(errors.New("openai: invalid final responses event"))
			}
			response = &final
			// Keep what OpenAI counted now: a stream error or cancel before EOF
			// must still hand the usage log these counters. An invalid count is
			// logged and marked here; finishResponses refuses it.
			_ = keepTerminalUsage(ctx, final, &out)
		case "response.failed", "error":
			out.Usage = terminalResponseUsage(ctx, chunk.Response)
			if err := images.settle(ctx, sink, &seq, terminalOutput(chunk.Response), "response_failed", "The response failed before the image was finished."); err != nil {
				return out, err
			}
			return failStream(req, sink, seq, parseStreamFailure("openai.responses", chunk.Type, []byte(raw)), out)
		}
	}
	if err := scanner.Err(); err != nil {
		return out, obs.warn(err)
	}
	if response == nil {
		return out, obs.warn(errors.New("openai: responses terminal lost"))
	}
	if req.Binding.RouteTypeID == SubscriptionRouteType && (terminal != "response.completed" || response.Status != "completed") {
		raw, _ := json.Marshal(response)
		return failStream(req, sink, seq, parseStreamFailure("openai.subscription.responses", terminal, raw), out)
	}
	return finishResponses(ctx, req, sink, *response, out, text, emittedReasoning, seq, images)
}
