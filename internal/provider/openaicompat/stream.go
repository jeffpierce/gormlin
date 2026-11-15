package openaicompat

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// delta is the message part of a choice. Reasoning arrives under
// reasoning_content (DeepSeek-style, Fireworks) or reasoning (OpenRouter,
// current vLLM); both are read whatever the dialect says, so nothing is lost.
type delta struct {
	Content          string      `json:"content"`
	Refusal          string      `json:"refusal"`
	Reasoning        string      `json:"reasoning"`
	ReasoningContent string      `json:"reasoning_content"`
	ToolCalls        []toolDelta `json:"tool_calls"`
}

// wireReply is one stream chunk or one whole non-streaming response.
type wireReply struct {
	Error   json.RawMessage `json:"error"`
	Model   string          `json:"model"`
	Choices []struct {
		Delta        delta  `json:"delta"`
		Message      delta  `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *usageWire `json:"usage"`
}

func (w wireReply) hasError() bool { return len(w.Error) > 0 && string(w.Error) != "null" }

// reply accumulates what the host has said so far.
type reply struct {
	text, reasoning strings.Builder
	tools           *toolAssembler
	finish          string
	refused         bool
	usage           *usageWire
	repairs         map[string]int
}

func newReply() *reply { return &reply{tools: newToolAssembler(), repairs: map[string]int{}} }

func (r *run) stream(ctx context.Context, body io.Reader, out seam.DispatchOutcome) (seam.DispatchOutcome, error) {
	reader := bufio.NewReader(body)
	for {
		first, err := reader.ReadByte()
		if err != nil {
			return out, err
		}
		if first == ' ' || first == '\n' || first == '\r' || first == '\t' {
			continue
		}
		if err := reader.UnreadByte(); err != nil {
			return out, err
		}
		if first == '{' {
			r.repaired(ctx, "bare_json_body", 1)
			return r.single(ctx, reader, out)
		}
		break
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	rep := newReply()
	finished, chunks := false, 0
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		line := strings.TrimSpace(scanner.Text())
		var raw string
		switch {
		case line == "":
			continue
		case strings.HasPrefix(line, ":"):
			rep.repairs["sse_comment"]++
			continue
		case strings.HasPrefix(line, "data:"):
			raw = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		case strings.HasPrefix(line, "{"):
			return out, errors.New("openaicompat: bare JSON mixed into event stream")
		default:
			continue
		}
		if raw == "[DONE]" {
			finished = true
			break
		}
		var chunk wireReply
		if json.Unmarshal([]byte(raw), &chunk) != nil {
			r.l.WarnContext(ctx, "openaicompat invalid stream event", "chunks_seen", chunks, "event_bytes", len(raw), "effect", "turn failed")
			return out, errors.New("openaicompat: invalid stream event")
		}
		chunks++
		if chunk.Model != "" {
			r.served = chunk.Model
		}
		if chunk.Usage != nil {
			usage, err := usageView(chunk.Usage)
			if err != nil {
				return out, err
			}
			out.Usage = usage
			r.usageFinal = len(chunk.Choices) == 0 || chunk.Choices[0].FinishReason != ""
			rep.usage = chunk.Usage
			r.usageSource = "final_chunk_empty_choices"
			if len(chunk.Choices) > 0 {
				r.usageSource = "chunk_with_choices"
				rep.repairs["usage_with_choices"]++
			}
		}
		if chunk.hasError() {
			rep.repairs["mid_stream_error"]++
			r.flushRepairs(ctx, rep)
			info := readErrorObject(chunk.Error)
			return r.fail(ctx, info.Status, info, out, nil)
		}
		if len(chunk.Choices) == 0 {
			if chunk.Usage == nil {
				rep.repairs["empty_chunk"]++
			}
			continue
		}
		choice := chunk.Choices[0]
		if choice.FinishReason == "error" {
			rep.repairs["finish_reason_error"]++
			r.flushRepairs(ctx, rep)
			return r.fail(ctx, 0, errInfo{Type: "finish_reason_error", Code: "error"}, out, nil)
		}
		if err := r.apply(ctx, rep, choiceBody(choice.Message, choice.Delta), true); err != nil {
			return out, err
		}
		if choice.FinishReason != "" {
			finished = true
			rep.finish = choice.FinishReason
		}
	}
	if err := scanner.Err(); err != nil {
		return out, err
	}
	r.flushRepairs(ctx, rep)
	if !finished {
		r.l.WarnContext(ctx, "openaicompat stream ended without a terminal", "chunks_seen", chunks, "effect", "turn failed")
		return out, errors.New("openaicompat: stream terminal lost")
	}
	return r.finishReply(ctx, rep, out)
}

// apply folds one delta into the reply, emitting visible text and reasoning.
func (r *run) apply(ctx context.Context, rep *reply, d delta, emit bool) error {
	rep.refused = rep.refused || d.Refusal != ""
	if thought, key := firstNonEmpty2(d.ReasoningContent, "reasoning_content", d.Reasoning, "reasoning"); thought != "" {
		r.noteReasoningKey(ctx, rep, key)
		rep.reasoning.WriteString(thought)
		r.reasoningBytes += len(thought)
		if emit {
			content := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockReasoning, Text: thought}}}
			if err := r.sink.Emit(openai.NewStreamEvent(r.req, r.nextSeq(), seam.StreamReasoningDelta, &content, false)); err != nil {
				return err
			}
		}
	}
	if text := d.Content + d.Refusal; text != "" {
		rep.text.WriteString(text)
		if emit {
			content := seam.TextContent(text)
			if err := r.sink.Emit(openai.NewStreamEvent(r.req, r.nextSeq(), seam.StreamContentDelta, &content, false)); err != nil {
				return err
			}
		}
	}
	for _, call := range d.ToolCalls {
		rep.tools.add(call)
	}
	return nil
}

func firstNonEmpty2(a, aKey, b, bKey string) (string, string) {
	if a != "" {
		return a, aKey
	}
	return b, bKey
}

// noteReasoningKey logs, once per dispatch, which reasoning key the host used
// and how that compares with the dialect.
func (r *run) noteReasoningKey(ctx context.Context, rep *reply, key string) {
	if rep.repairs["reasoning_key:"+key]++; rep.repairs["reasoning_key:"+key] > 1 {
		return
	}
	field := r.a.settings.Dialect.ReasoningField
	match := "assumed"
	if field.Known() {
		match = "matches_dialect"
		if field.Value != key {
			match = "differs_from_dialect:" + field.Value
		}
	}
	r.l.DebugContext(ctx, "openaicompat reasoning field seen", "key", key, "dialect", match)
}

func (r *run) flushRepairs(ctx context.Context, rep *reply) {
	for kind, n := range rep.repairs {
		if !strings.HasPrefix(kind, "reasoning_key:") {
			r.repaired(ctx, kind, n)
		}
	}
	rep.repairs = map[string]int{}
}
