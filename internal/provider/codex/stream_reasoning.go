package codex

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	notifyReasoningSummaryDelta = "item/reasoning/summaryTextDelta"
	notifyReasoningTextDelta    = "item/reasoning/textDelta"
	notifyReasoningPartAdded    = "item/reasoning/summaryPartAdded"
)

// reasoningTracker remembers what reasoning text was streamed per item so the
// completed item only adds what the live stream missed. The message sink
// saves every emitted reasoning delta as a reasoning block on the response.
type reasoningTracker struct {
	streamed map[string]*strings.Builder
	breakDue map[string]bool
}

func newReasoningTracker() reasoningTracker {
	return reasoningTracker{streamed: map[string]*strings.Builder{}, breakDue: map[string]bool{}}
}

func (r reasoningTracker) next(itemID, delta string) string {
	builder := r.streamed[itemID]
	if builder == nil {
		builder = &strings.Builder{}
		r.streamed[itemID] = builder
	}
	if r.breakDue[itemID] && builder.Len() > 0 {
		delta = "\n\n" + delta
	}
	r.breakDue[itemID] = false
	builder.WriteString(delta)
	return delta
}

func (e turnEmitter) emitReasoning(itemID, text string) error {
	if text == "" {
		return nil
	}
	delta := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockReasoning, Text: text, ProviderItemID: itemID}}}
	id := itemID
	return e.a.emit(e.sink, e.seq, e.messageID, seam.StreamReasoningDelta, &delta, &id, false, nil)
}

// observeReasoningDelta streams summary (and raw, when Codex sends it)
// reasoning text live, exactly like the OpenAI API route's summaries.
func (e turnEmitter) observeReasoningDelta(method string, params json.RawMessage) error {
	var wire struct {
		ItemID string `json:"itemId"`
		Delta  string `json:"delta"`
	}
	if json.Unmarshal(params, &wire) != nil || wire.ItemID == "" {
		e.log.Warn("codex: reasoning delta unqualified", e.coordinates("method", method, "effect", "reasoning delta dropped")...)
		e.record("reasoning_delta_unqualified")
		return nil
	}
	if method == notifyReasoningPartAdded {
		e.signals.reasoning.breakDue[wire.ItemID] = true
		return nil
	}
	return e.emitReasoning(wire.ItemID, e.signals.reasoning.next(wire.ItemID, wire.Delta))
}

// completeReasoning reconciles a completed reasoning item with the stream. A
// turn that streamed nothing still saves the item's summary; a mismatch keeps
// the streamed text rather than duplicating it.
func (e turnEmitter) completeReasoning(raw json.RawMessage) error {
	var item struct {
		ID      string   `json:"id"`
		Summary []string `json:"summary"`
		Content []string `json:"content"`
	}
	if json.Unmarshal(raw, &item) != nil || item.ID == "" {
		e.log.Warn("codex: reasoning item unqualified", e.coordinates("effect", "reasoning item dropped")...)
		e.record("reasoning_item_unqualified")
		return nil
	}
	parts := item.Summary
	if len(parts) == 0 {
		parts = item.Content
	}
	completed := strings.Join(parts, "\n\n")
	streamed := ""
	if builder := e.signals.reasoning.streamed[item.ID]; builder != nil {
		streamed = builder.String()
	}
	decision := "complete"
	switch {
	case completed == "" && streamed == "":
		decision = "empty"
	case streamed == "":
		decision = "completed_item_emitted"
		if err := e.emitReasoning(item.ID, e.signals.reasoning.next(item.ID, completed)); err != nil {
			return err
		}
	case strings.HasPrefix(completed, streamed) && completed != streamed:
		decision = "suffix_emitted"
		suffix := strings.TrimPrefix(completed, streamed)
		e.signals.reasoning.streamed[item.ID].WriteString(suffix)
		if err := e.emitReasoning(item.ID, suffix); err != nil {
			return err
		}
	case completed != streamed && completed != "":
		decision = "stream_kept"
	}
	e.log.Info("codex: native reasoning item", e.coordinates("receipt", true, "item_id", item.ID, "summary_parts", len(item.Summary),
		"content_parts", len(item.Content), "streamed_chars", len(streamed), "completed_chars", len(completed), "decision", decision)...)
	return nil
}
