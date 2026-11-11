package openai

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"unicode/utf8"
)

// toolCountOf reads only the tools array length of an encoded request body.
func toolCountOf(body []byte) int {
	var w struct {
		Tools []json.RawMessage `json:"tools"`
	}
	if json.Unmarshal(body, &w) != nil {
		return 0
	}
	return len(w.Tools)
}

// preparedRequest logs the shape of the body actually sent (Debug). It is only
// called when debug is enabled. Counts, flags and short enum values only.
func (o *dispatchObs) preparedRequest(ctx context.Context, body []byte) {
	if o == nil || !o.debug {
		return
	}
	var w struct {
		Model               string            `json:"model"`
		Stream              bool              `json:"stream"`
		Store               *bool             `json:"store"`
		Include             []string          `json:"include"`
		MaxOutputTokens     *int              `json:"max_output_tokens"`
		MaxCompletionTokens *int              `json:"max_completion_tokens"`
		Temperature         *float64          `json:"temperature"`
		ReasoningEffort     *string           `json:"reasoning_effort"`
		Reasoning           map[string]string `json:"reasoning"`
		Tools               []json.RawMessage `json:"tools"`
		Input               []json.RawMessage `json:"input"`
		Messages            []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(body, &w); err != nil {
		o.log.DebugContext(ctx, "openai prepared request observation", "receipt", true,
			"decode_failed", true, "body_bytes", len(body))
		return
	}
	items := w.Input
	if len(items) == 0 {
		items = w.Messages
	}
	kinds := map[string]int{}
	imageParts, imageBytes := countImages(items)
	for _, raw := range items {
		var it struct {
			Type string `json:"type"`
			Role string `json:"role"`
		}
		_ = json.Unmarshal(raw, &it)
		key := it.Type
		if key == "" {
			key = "role:" + it.Role
		} else if it.Role != "" {
			key += "/role:" + it.Role
		}
		kinds[safeKind(key)]++
	}
	maxTokens := w.MaxOutputTokens
	if maxTokens == nil {
		maxTokens = w.MaxCompletionTokens
	}
	attrs := []any{"receipt", true, "boundary", "prepared_request_before_transport",
		"body_bytes", len(body), "model", w.Model, "stream", w.Stream,
		"max_tokens_present", maxTokens != nil, "temperature_present", w.Temperature != nil,
		"tool_count", len(w.Tools), "item_count", len(items), "image_parts", imageParts, "image_bytes", imageBytes,
		"include", strings.Join(w.Include, ","), "include_count", len(w.Include),
		"reasoning_present", w.Reasoning != nil,
		"reasoning_effort_sent", firstNonEmpty(w.Reasoning["effort"], derefString(w.ReasoningEffort)),
		"reasoning_summary_sent", w.Reasoning["summary"],
		"items_by_type", slog.GroupValue(attrsToSlog(sortedAttrs(kinds, nil))...)}
	if w.Store != nil {
		attrs = append(attrs, "store", *w.Store)
	}
	if maxTokens != nil {
		attrs = append(attrs, "max_tokens", *maxTokens)
	}
	o.log.DebugContext(ctx, "openai prepared request observation", attrs...)
}

// openAIDefaultTemperature is OpenAI's sampling default; leaving it out of a
// reasoning request changes nothing, so that omission is Debug, not WARN.
const openAIDefaultTemperature = 1.0

// temperatureDecision records a configured temperature the request leaves out
// because reasoning effort is not none (temperatureAccepted). It is a WARN when
// the configured value differs from OpenAI's default, so the setting is not
// applied as configured; the dispatch logger carries the operation id.
func (o *dispatchObs) temperatureDecision(ctx context.Context, temperature *float64, effort string) {
	if o == nil || temperature == nil || temperatureAccepted(effort) {
		return
	}
	attrs := []any{"decision_point", "request_encoding", "temperature_omitted", true,
		"reason", "reasoning_effort_not_none", "reasoning_effort_sent", effort, "configured_temperature", *temperature}
	if *temperature == openAIDefaultTemperature {
		o.log.DebugContext(ctx, "openai temperature omitted", attrs...)
		return
	}
	warnOnce(o.log, "temperature|"+effort+"|"+strconv.FormatFloat(*temperature, 'g', -1, 64), "openai configured temperature not sent", append(attrs, "effect", "configured temperature ignored for this request")...)
}

// countImages counts image content parts and their decoded bytes across both
// wire shapes. It reads only sizes; image data is never logged.
func countImages(items []json.RawMessage) (parts, bytes int) {
	for _, raw := range items {
		var it struct {
			Content json.RawMessage `json:"content"`
			// Output is a Responses function_call_output: a tool result's parts.
			Output json.RawMessage `json:"output"`
		}
		var content []struct {
			Type     string          `json:"type"`
			ImageURL json.RawMessage `json:"image_url"`
		}
		if json.Unmarshal(raw, &it) != nil {
			continue
		}
		if json.Unmarshal(it.Content, &content) != nil && json.Unmarshal(it.Output, &content) != nil {
			continue
		}
		for _, c := range content {
			if c.Type != "image_url" && c.Type != "input_image" {
				continue
			}
			url := ""
			if json.Unmarshal(c.ImageURL, &url) != nil {
				var obj struct {
					URL string `json:"url"`
				}
				_ = json.Unmarshal(c.ImageURL, &obj)
				url = obj.URL
			}
			parts++
			if i := strings.Index(url, ";base64,"); i >= 0 {
				b64 := url[i+8:]
				n := len(b64) / 4 * 3
				for k := len(b64); k > 0 && k > len(b64)-2 && b64[k-1] == '='; k-- {
					n--
				}
				bytes += n
			}
		}
	}
	return parts, bytes
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// safeKind bounds item descriptors to short, charset-limited tokens.
func safeKind(k string) string {
	if len(k) > 48 {
		k = k[:48]
	}
	return strconv.QuoteToASCII(k)[1 : len(strconv.QuoteToASCII(k))-1]
}

// completion logs the completed response's structure (Debug): output items by
// type and, for reasoning items, id/summary shape/encrypted presence. No text.
func (o *dispatchObs) completion(ctx context.Context, response responsesWire) {
	if o == nil || !o.debug {
		return
	}
	types := map[string]int{}
	attrs := []any{"receipt", true, "status", response.Status,
		"incomplete_reason", response.IncompleteDetails.Reason, "output_items", len(response.Output)}
	reasoning := 0
	messageTextChars, messageTextParts := 0, 0
	for _, item := range response.Output {
		types[safeKind(item.Type)]++
		if item.Type == "message" {
			for _, part := range item.Content {
				if part.Type == "output_text" {
					messageTextChars += utf8.RuneCountInString(part.Text)
					messageTextParts++
				}
			}
		}
		if item.Type != "reasoning" {
			continue
		}
		chars := 0
		for _, p := range item.Summary {
			chars += len(p.Text)
		}
		if reasoning < 16 {
			attrs = append(attrs, slog.Group("reasoning_"+strconv.Itoa(reasoning),
				"id", item.ID, "summary_parts", len(item.Summary), "summary_chars", chars,
				"encrypted_content_present", item.EncryptedContent != "",
				"encrypted_content_len", len(item.EncryptedContent)))
		}
		reasoning++
	}
	attrs = append(attrs, "message_text_chars", messageTextChars, "message_text_parts", messageTextParts,
		"reasoning_items", reasoning,
		"output_items_by_type", slog.GroupValue(attrsToSlog(sortedAttrs(types, nil))...))
	o.log.DebugContext(ctx, "openai completed response observation", attrs...)
}
