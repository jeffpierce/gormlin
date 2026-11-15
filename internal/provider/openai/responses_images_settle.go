package openai

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// settle closes this dispatch's hosted image calls when the response ends any
// way other than completed: a provider stop (refusal, content filter, an
// incomplete reply), a failed or cancelled status, or a response.failed or
// error event. An image_generation_call the terminal output carries with its
// image or its failure is recorded first, because OpenAI billed it and the
// user should see it; every other call that opened a "Generating image" card
// then closes as a named failure with code, so no card is left running and
// the transcript keeps the failure row (the partial frames carry it even
// though the failed turn keeps no AssistantContent).
func (r *responsesImages) settle(ctx context.Context, sink seam.StreamSink, seq *int64, output []responsesOutputItem, code, message string) error {
	if r == nil {
		return nil
	}
	for _, item := range output {
		if item.Type == "image_generation_call" && item.ID != "" && (item.Result != "" || item.Status == "failed" || item.Error != nil) {
			if _, err := r.record(ctx, sink, seq, item); err != nil {
				return err
			}
		}
	}
	_, err := r.abandon(ctx, sink, seq, code, message)
	return err
}

// terminalOutput reads the output items of a response.failed or error event's
// response object, when it has one; an unreadable object yields none.
func terminalOutput(raw json.RawMessage) []responsesOutputItem {
	if len(raw) == 0 {
		return nil
	}
	var response struct {
		Output []responsesOutputItem `json:"output"`
	}
	if json.Unmarshal(raw, &response) != nil {
		return nil
	}
	return response.Output
}

// stopCode and statusCode name the image failure for a stopped or
// non-completed response; boundedCode keeps them in the closed code grammar.
func stopCode(stop string) string { return imageEndCode("provider_stopped_", stop) }

func statusCode(status string) string { return imageEndCode("response_", status) }

func imageEndCode(prefix, value string) string {
	if token := boundedCode(value); token != "" {
		return prefix + token
	}
	return prefix + "unrecognized"
}

// Keep every stored result once even when the terminal object omits a done
// item. A repaired omission is observable, but does not discard paid output.
func (r *responsesImages) unrepresented(ctx context.Context, output []responsesOutputItem) []seam.ContentBlock {
	if r == nil {
		return nil
	}
	represented := make(map[string]bool)
	for _, item := range output {
		if item.Type == "image_generation_call" {
			represented[item.ID] = true
		}
	}
	var ids []string
	for id := range r.blocks {
		if !represented[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	blocks := make([]seam.ContentBlock, 0, len(ids))
	for _, id := range ids {
		blocks = append(blocks, r.blocks[id])
	}
	if len(ids) > 0 {
		if obs := obsFrom(ctx); obs != nil {
			obs.log.WarnContext(ctx, "openai terminal image omissions repaired", "omitted_items", len(ids), "effect", "stored image results retained in canonical reply")
		}
	}
	return blocks
}
