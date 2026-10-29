package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type wireResponse struct {
	Candidates     []wireCandidate     `json:"candidates"`
	PromptFeedback *wirePromptFeedback `json:"promptFeedback,omitempty"`
	UsageMetadata  *wireUsageMetadata  `json:"usageMetadata,omitempty"`
	ModelVersion   string              `json:"modelVersion,omitempty"`
	ResponseID     string              `json:"responseId,omitempty"`
	Error          json.RawMessage     `json:"error,omitempty"`
}
type wireCandidate struct {
	Content       *wireContent `json:"content,omitempty"`
	FinishReason  string       `json:"finishReason,omitempty"`
	FinishMessage string       `json:"finishMessage,omitempty"`
	Index         *int         `json:"index,omitempty"`
}
type wirePromptFeedback struct {
	BlockReason        string `json:"blockReason,omitempty"`
	BlockReasonMessage string `json:"blockReasonMessage,omitempty"`
}
type wireUsageMetadata struct {
	PromptTokenCount        *int64 `json:"promptTokenCount,omitempty"`
	CachedContentTokenCount *int64 `json:"cachedContentTokenCount,omitempty"`
	CandidatesTokenCount    *int64 `json:"candidatesTokenCount,omitempty"`
	ToolUsePromptTokenCount *int64 `json:"toolUsePromptTokenCount,omitempty"`
	ThoughtsTokenCount      *int64 `json:"thoughtsTokenCount,omitempty"`
	TotalTokenCount         *int64 `json:"totalTokenCount,omitempty"`
	// CandidatesTokensDetails splits output by modality; IMAGE tokens are an
	// image-output model's images (priced apart, decode_emit.go usage).
	CandidatesTokensDetails []struct {
		Modality   string `json:"modality"`
		TokenCount *int64 `json:"tokenCount"`
	} `json:"candidatesTokensDetails,omitempty"`
	// ServiceTier is the tier Google billed this request under ("standard",
	// "batch", "flex", "priority"); usage valuation prices by it.
	ServiceTier string `json:"serviceTier,omitempty"`
}

func decode(ctx context.Context, body io.Reader, req seam.DispatchRequest, sink seam.StreamSink, binding seam.BindingCoordinate) (seam.DispatchOutcome, map[string]int64, string, error) {
	d := newDecoder(req, sink, binding, "")
	err := d.run(ctx, body)
	return d.out, d.facts, d.lastID, err
}

func (d *decoder) run(ctx context.Context, body io.Reader) error {
	d.ctx = ctx
	if err := d.emit(seam.StreamMessageStarted, nil, nil, nil); err != nil {
		return err
	}
	var err error
	if d.req.Command.Stream {
		var data []string
		consume := func() error {
			if len(data) == 0 {
				return nil
			}
			var response wireResponse
			if err := json.Unmarshal([]byte(strings.Join(data, "\n")), &response); err != nil {
				return unmarshalFailure(err, "invalid_stream_json")
			}
			data = nil
			return d.chunk(response)
		}
		err = scanLines(ctx, body, func(line []byte) error {
			trim := strings.TrimSpace(string(line))
			if trim == "" {
				return consume()
			}
			if strings.HasPrefix(trim, ":") || strings.HasPrefix(trim, "event:") {
				return nil
			}
			if strings.HasPrefix(trim, "data:") {
				trim = strings.TrimSpace(strings.TrimPrefix(trim, "data:"))
			}
			if trim == "[DONE]" {
				return consume()
			}
			data = append(data, trim)
			return nil
		})
		if err == nil {
			err = consume()
		}
	} else {
		var raw []byte
		raw, err = io.ReadAll(io.LimitReader(body, maxMediaRecordBytes+1))
		if err == nil && len(raw) > maxMediaRecordBytes {
			err = fail("response_size_exceeded")
		} else if err != nil {
			err = fail("response_read_failed")
		}
		if err == nil {
			var response wireResponse
			if uerr := json.Unmarshal(raw, &response); uerr != nil {
				err = unmarshalFailure(uerr, "invalid_response_json")
			} else {
				err = d.chunk(response)
			}
		}
	}
	if ctx.Err() != nil {
		err = ctx.Err()
		d.out.StopReason = seam.StopReasonCancelled
	}
	var protocol *protocolError
	if errors.As(err, &protocol) && d.out.TerminalEventType == "" {
		kind := "unreadable_response"
		if protocol.reason == "image_output_unsupported" {
			kind = protocol.reason
		}
		err = d.failWith(finishFailure{kind: kind, token: protocol.reason, detail: protocol.detail()})
	}
	if err == nil && d.finishReason == "" && d.out.TerminalEventType == "" {
		err = fail("stream_terminal_lost")
	}
	if err == nil && d.finishReason != "" && d.out.TerminalEventType == "" {
		if err = d.emit(seam.StreamMessageCompleted, nil, nil, nil); err == nil {
			d.out.TerminalEventType = seam.StreamMessageCompleted
		}
	}
	if err == nil && d.out.TerminalEventType != "" && len(d.parts) > 0 {
		d.out.AssistantContent = &seam.Content{Blocks: append([]seam.ContentBlock(nil), d.parts...)}
	}
	if errors.Is(err, context.Canceled) && d.out.AssistantContent == nil {
		d.out.AssistantContent = d.stoppedText()
	}
	d.tally.finishReason, d.tally.serviceTier, d.tally.facts = d.finishReason, d.serviceTier, d.facts
	return err
}

func unmarshalFailure(err error, fallback string) error {
	if strings.Contains(err.Error(), "unsupported_response_part") {
		return &protocolError{reason: "unsupported_response_part"}
	}
	return &protocolError{reason: fallback}
}

func (d *decoder) chunk(response wireResponse) error {
	if d.out.TerminalEventType != "" {
		return nil
	}
	d.tally.chunks++
	if rawPresent(response.Error) {
		return d.failWith(finishFailure{kind: "stream_error", stream: parseStreamError(response.Error)})
	}
	if len(response.Candidates) > 1 {
		return &protocolError{reason: "multiple_candidates_unsupported"}
	}
	if response.ResponseID != "" {
		if !boundedToken(response.ResponseID, 512) {
			return &protocolError{reason: "response_id_invalid"}
		}
		if d.lastID != "" && d.lastID != response.ResponseID {
			return &protocolError{reason: "response_id_changed"}
		}
		d.lastID = response.ResponseID
	}
	if response.UsageMetadata != nil {
		d.usage(response.UsageMetadata)
	}
	if response.PromptFeedback != nil && response.PromptFeedback.BlockReason != "" && len(response.Candidates) == 0 {
		return d.failWith(finishFailure{kind: "prompt_blocked", token: enumToken(response.PromptFeedback.BlockReason),
			detail: sanitizeProviderText(response.PromptFeedback.BlockReasonMessage)})
	}
	for _, candidate := range response.Candidates {
		if candidate.Index != nil && *candidate.Index != 0 {
			return &protocolError{reason: "unexpected_candidate_index"}
		}
		if candidate.Content != nil {
			for _, raw := range candidate.Content.Parts {
				if err := d.acceptPart(raw); err != nil {
					return err
				}
			}
		}
		if candidate.FinishReason != "" {
			return d.finish(candidate.FinishReason, candidate.FinishMessage)
		}
	}
	return nil
}

func (d *decoder) acceptPart(raw wirePart) error {
	partIndex := d.tally.parts
	d.tally.parts++
	part, call, providerID, err := d.part(raw)
	if err != nil {
		var protocol *protocolError
		if errors.As(err, &protocol) {
			protocol.attachPartFacts(raw, partIndex)
			d.tally.partFailure = protocol
			if d.onPartRefused != nil {
				d.onPartRefused(protocol)
			}
		}
		return err
	}
	if part != nil {
		d.parts = append(d.parts, *part)
		if part.ProviderPart != nil {
			d.tally.signedParts++
		}
		if part.Type == seam.ContentBlockImage {
			if err := d.emit(seam.StreamContentDelta, provider.GeneratedImageDelta(*part), nil, nil); err != nil {
				return err
			}
		} else if part.Text != "" {
			typ := seam.StreamContentDelta
			if part.Type == seam.ContentBlockReasoning {
				typ = seam.StreamReasoningDelta
				d.tally.thoughtParts++
			} else {
				d.tally.textParts++
			}
			content := seam.Content{Blocks: []seam.ContentBlock{{Type: part.Type, Text: part.Text}}}
			if err := d.emit(typ, &content, nil, nil); err != nil {
				return err
			}
		}
	}
	if call != nil {
		d.out.ToolCalls = append(d.out.ToolCalls, *call)
		return d.emitTool(*call, providerID)
	}
	return nil
}

func (d *decoder) finish(reason, message string) error {
	if d.finishReason != "" {
		return &protocolError{reason: "duplicate_finish_reason"}
	}
	token := enumToken(reason)
	if token == "" {
		token = "UNRECOGNIZED"
	}
	d.finishReason = token
	switch token {
	case "STOP":
		d.out.StopReason = seam.StopReasonEndTurn
	case "MAX_TOKENS":
		if len(d.out.ToolCalls) > 0 {
			d.out.StopReason = seam.StopReasonMaxTokens
			return d.failWith(finishFailure{kind: "max_tokens_tool_turn_truncated", token: token, detail: sanitizeProviderText(message)})
		}
		d.out.StopReason = seam.StopReasonMaxTokens
	default:
		return d.failWith(finishFailure{kind: finishKind(token), token: token, detail: sanitizeProviderText(message)})
	}
	if len(d.out.ToolCalls) > 0 {
		d.out.StopReason = seam.StopReasonToolUse
	}
	return nil
}

// stoppedText is the canonical content of a reply that Stop cut off: the plain
// text the operator already saw, in order, so the next request replays it as
// the assistant turn. Reasoning, tool calls, media and signed parts cannot be
// replayed from a partial reply and are left out.
func (d *decoder) stoppedText() *seam.Content {
	content := &seam.Content{}
	for _, b := range d.parts {
		if b.Type == seam.ContentBlockText && b.ProviderPart == nil && b.Text != "" {
			content.Blocks = append(content.Blocks, b)
		}
	}
	if len(content.Blocks) == 0 {
		return nil
	}
	return content
}
