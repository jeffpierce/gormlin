package openai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type responsesTextPart struct {
	streamed strings.Builder
	complete string
	done     bool
}

type responsesText struct {
	emitted      strings.Builder
	unidentified strings.Builder
	parts        map[string]*responsesTextPart
}

const unidentifiedOutputTextKey = "\x00output_text"

func newResponsesText() *responsesText {
	return &responsesText{parts: map[string]*responsesTextPart{}}
}

func responseTextPartKey(itemID string, contentIndex *int) string {
	index := "unindexed"
	if contentIndex != nil {
		index = fmt.Sprint(*contentIndex)
	}
	return itemID + ":" + index
}

func (t *responsesText) partKey(itemID string, contentIndex *int) string {
	key := responseTextPartKey(itemID, contentIndex)
	unknown := responseTextPartKey(itemID, nil)
	if contentIndex != nil {
		if _, exists := t.parts[key]; !exists {
			if part := t.parts[unknown]; part != nil {
				delete(t.parts, unknown)
				t.parts[key] = part
			}
		}
		return key
	}
	prefix := itemID + ":"
	match := ""
	for candidate := range t.parts {
		if !strings.HasPrefix(candidate, prefix) {
			continue
		}
		if match != "" {
			return key
		}
		match = candidate
	}
	if match != "" {
		return match
	}
	return key
}

func (t *responsesText) part(key string) *responsesTextPart {
	part := t.parts[key]
	if part == nil {
		part = &responsesTextPart{}
		t.parts[key] = part
	}
	return part
}

func (t *responsesText) delta(req seam.DispatchRequest, sink seam.StreamSink, seq *int64, key, value string) error {
	if value == "" {
		return nil
	}
	delta := seam.TextContent(value)
	if err := sink.Emit(event(req, *seq, seam.StreamContentDelta, &delta, false)); err != nil {
		return err
	}
	*seq++
	t.emitted.WriteString(value)
	if key == unidentifiedOutputTextKey {
		t.unidentified.WriteString(value)
	} else if key != "" {
		t.part(key).streamed.WriteString(value)
	}
	return nil
}

func (t *responsesText) done(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, seq *int64,
	itemID string, contentIndex *int, value, cause string) error {
	key := t.partKey(itemID, contentIndex)
	part := t.part(key)
	if itemID == "" && !part.done && part.streamed.Len() == 0 && t.emitted.Len() > 0 && t.unidentified.Len() == 0 {
		// A final output item without an id cannot be matched to its streamed
		// part (seen on content-filter / incomplete stops). Reconcile against
		// everything already shown: emit only a true suffix, never re-emit
		// shown text, and never emit text that does not match it.
		shown := t.emitted.String()
		switch {
		case strings.HasPrefix(value, shown):
			part.streamed.WriteString(shown)
		case strings.HasPrefix(shown, value):
			part.done, part.complete = true, value
			t.receipt(ctx, "already_streamed", cause+"_unidentified_item", contentIndex, 0)
			return nil
		default:
			part.done, part.complete = true, value
			t.receipt(ctx, "unmatched_final_text_not_emitted", cause+"_unidentified_item", contentIndex, 0)
			return nil
		}
	}
	if part.streamed.Len() == 0 {
		t.bindUnidentifiedPart(part, value)
		if part.streamed.Len() == 0 && t.unidentified.Len() > 0 {
			return nil
		}
	}
	if part.done {
		if value != part.complete {
			return rejectResponse("streamed_text_mismatch", "openai: completed text part changed after its done event")
		}
		t.receipt(ctx, "suppress_duplicate", "text_part_already_reconciled", contentIndex, 0)
		return nil
	}
	streamed := part.streamed.String()
	if !strings.HasPrefix(value, streamed) {
		return rejectResponse("streamed_text_mismatch", "openai: streamed text does not match completed text part")
	}
	suffix := strings.TrimPrefix(value, streamed)
	if err := t.delta(req, sink, seq, key, suffix); err != nil {
		return err
	}
	part.done, part.complete = true, value
	if suffix != "" {
		t.receipt(ctx, "emit_missing_text", cause, contentIndex, utf8.RuneCountInString(suffix))
	} else {
		t.receipt(ctx, "already_streamed", cause, contentIndex, 0)
	}
	return nil
}

func (t *responsesText) receipt(ctx context.Context, decision, cause string, contentIndex *int, chars int) {
	if obs := obsFrom(ctx); obs != nil {
		obs.log.InfoContext(ctx, "openai response text reconciled", "receipt", true,
			"decision_point", "message_text_recovery", "decision", decision, "cause", cause,
			"content_index", indexValue(contentIndex), "message_text_chars", chars)
	}
}

func (t *responsesText) itemDone(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, seq *int64,
	item responsesOutputItem, cause string) error {
	for index, part := range item.Content {
		if part.Type != "output_text" {
			continue
		}
		if err := t.done(ctx, req, sink, seq, item.ID, &index, part.Text, cause); err != nil {
			return err
		}
	}
	return nil
}

func (t *responsesText) bindUnidentifiedPart(part *responsesTextPart, value string) {
	remaining := t.unidentified.String()
	if remaining == "" {
		return
	}
	switch {
	case strings.HasPrefix(value, remaining):
		part.streamed.WriteString(remaining)
		t.unidentified.Reset()
	case strings.HasPrefix(remaining, value):
		part.streamed.WriteString(value)
		t.unidentified.Reset()
		t.unidentified.WriteString(strings.TrimPrefix(remaining, value))
	}
}

func (t *responsesText) final(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, seq *int64,
	output []responsesOutputItem) error {
	matched := make(map[string]bool)
	var terminalText strings.Builder
	for _, item := range output {
		if item.Type == "message" {
			if err := t.itemDone(ctx, req, sink, seq, item, "response.completed_output"); err != nil {
				return err
			}
			for index, part := range item.Content {
				if part.Type == "output_text" {
					matched[t.partKey(item.ID, &index)] = true
					terminalText.WriteString(part.Text)
				}
			}
		}
	}
	for key, part := range t.parts {
		if !matched[key] && (part.streamed.Len() > 0 || part.complete != "") {
			// Some stopped replies omit message ids. Exact whole-text equality
			// proves nothing displayed was dropped even without those ids.
			if terminalText.String() == t.emitted.String() {
				t.receipt(ctx, "matched_without_item_id", "terminal_text_equals_stream", nil, 0)
				continue
			}
			return rejectResponse("streamed_text_missing", "openai: streamed text part missing from completed response")
		}
	}
	if t.unidentified.Len() > 0 {
		return errors.New("openai: streamed text has no matching message part")
	}
	return nil
}

func (t *responsesText) value() string { return t.emitted.String() }

func indexValue(index *int) int {
	if index == nil {
		return -1
	}
	return *index
}
