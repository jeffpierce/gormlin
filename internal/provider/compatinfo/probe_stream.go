package compatinfo

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxProbeStream = 1 << 20

// Partial facts survive every failure. Only a qualified terminal stream may
// publish dialect conclusions. No reply/reasoning text or error body is kept.
type streamObservation struct {
	Chunks, UsageChunks int
	ChoiceChunks        int
	Reasoning, Terminal string
	RequestID           string
	ErrorInBody         bool
	Usage               *seam.Usage
	UsageComplete       bool // latest object qualifies every retained numeric field
	Err, CaptureErr     error
}

func observeStream(body io.Reader) streamObservation {
	return observeProbeStream(context.Background(), body, nil)
}

func observeProbeStream(ctx context.Context, body io.Reader, capture func(streamObservation) error) streamObservation {
	var obs streamObservation
	limited := &io.LimitedReader{R: body, N: maxProbeStream + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 0, 64*1024), maxProbeStream+1)
	var data []string
	event := ""
	consume := func() bool {
		if len(data) == 0 && event != "error" {
			event = ""
			return false
		}
		raw := strings.Join(data, "\n")
		data = nil
		providerError := event == "error"
		event = ""
		if raw == "[DONE]" && !providerError {
			obs.Terminal = "done"
			return true
		}
		before := obs.UsageChunks
		err := obs.chunk([]byte(raw))
		if providerError {
			obs.ErrorInBody, err = true, typed("stream_provider_error", 0)
		}
		obs.Err = err
		if obs.UsageChunks > before && capture != nil {
			if err := capture(obs); err != nil && obs.CaptureErr == nil {
				obs.CaptureErr = err
			}
		}
		if err != nil {
			return true
		}
		return false
	}
	for scanner.Scan() {
		if ctx.Err() != nil {
			obs.Err = ctx.Err()
			break
		}
		if limited.N == 0 {
			obs.Err = typed("stream_too_large", 0)
			break
		}
		line := scanner.Text()
		if line == "" {
			if consume() {
				break
			}
			continue
		}
		if strings.HasPrefix(line, "event:") {
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		}
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if obs.Err == nil && obs.Terminal != "done" {
		consume()
	}
	if obs.Err == nil {
		switch {
		case ctx.Err() != nil:
			obs.Err = ctx.Err()
		case limited.N == 0:
			obs.Err = typed("stream_too_large", 0)
		case errors.Is(scanner.Err(), bufio.ErrTooLong):
			obs.Err = typed("stream_too_large", 0)
		case scanner.Err() != nil:
			obs.Err = typed("stream_read_failed", 0)
		case obs.ChoiceChunks == 0:
			obs.Err = typed("stream_invalid", 0)
		case obs.Terminal != "done":
			obs.Err = typed("stream_terminal_missing", 0)
		}
	}
	return obs
}

func (o *streamObservation) chunk(raw []byte) error {
	valid, usageErr := o.envelopeUsage(raw)
	var chunk struct {
		Choices []struct {
			Delta  map[string]json.RawMessage `json:"delta"`
			Finish string                     `json:"finish_reason"`
		} `json:"choices"`
	}
	if !openai.JSONObject(raw) || json.Unmarshal(raw, &chunk) != nil {
		return typed("stream_invalid", 0)
	}
	if usageErr != nil {
		return usageErr
	}
	if o.ErrorInBody {
		return typed("stream_provider_error", 0)
	}
	choiceValid := false
	for _, choice := range chunk.Choices {
		known := choice.Finish != ""
		if known {
			o.Terminal = "finish_reason"
		}
		for _, key := range []string{"role", "content", "refusal", "reasoning_content", "reasoning"} {
			value, exists := choice.Delta[key]
			if !exists || !present(value) {
				continue
			}
			var s string
			if json.Unmarshal(value, &s) != nil {
				return typed("stream_invalid", 0)
			}
			known = true
			if o.Reasoning == "" && (key == "reasoning" || key == "reasoning_content") && s != "" {
				o.Reasoning = key
			}
		}
		if calls, exists := choice.Delta["tool_calls"]; exists && present(calls) {
			var values []json.RawMessage
			if json.Unmarshal(calls, &values) != nil {
				return typed("stream_invalid", 0)
			}
			for _, value := range values {
				if !validProbeToolChunk(value) {
					return typed("stream_invalid", 0)
				}
			}
			known = known || len(values) > 0
		}
		choiceValid = choiceValid || known
	}
	if choiceValid {
		o.ChoiceChunks++
	}
	valid = valid || choiceValid
	if !valid {
		return typed("stream_invalid", 0)
	}
	o.Chunks++
	return nil
}

func present(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null"
}

func (o streamObservation) complete() bool {
	return o.Err == nil && o.ChoiceChunks > 0 && o.Terminal == "done"
}

func validProbeToolChunk(raw json.RawMessage) bool {
	var call struct {
		Index    *int                       `json:"index"`
		ID       string                     `json:"id"`
		Type     string                     `json:"type"`
		Function map[string]json.RawMessage `json:"function"`
	}
	if !openai.JSONObject(raw) || json.Unmarshal(raw, &call) != nil || call.Index == nil || *call.Index < 0 {
		return false
	}
	known := call.ID != ""
	for _, field := range []string{"name", "arguments"} {
		if value, exists := call.Function[field]; exists {
			var text string
			if !present(value) || json.Unmarshal(value, &text) != nil {
				return false
			}
			known = true
		}
	}
	return known
}

// All probe requests ask for usage. Its frequency cannot prove unsolicited usage.
func (o streamObservation) usageField() compatdialect.Field {
	if !o.complete() {
		return compatdialect.Field{State: compatdialect.Unknown}
	}
	if o.UsageChunks == 0 {
		return compatdialect.Observe(compatdialect.UsageAbsent)
	}
	return compatdialect.Observe(compatdialect.UsageRequestIncludeUsage)
}

func (o streamObservation) reasoningField() compatdialect.Field {
	if !o.complete() || o.Reasoning == "" {
		return compatdialect.Field{State: compatdialect.Unknown}
	}
	return compatdialect.Observe(o.Reasoning)
}
