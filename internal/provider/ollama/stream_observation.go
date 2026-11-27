package ollama

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash"
	"log/slog"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type streamObservation struct {
	textHash, reasoningHash          hash.Hash
	textBytes, reasoningBytes        int
	doneFrameSeen, doneReasonPresent bool
	doneReason, doneReasonKind       string
	// reasoningReceivedBytes counts Ollama thinking bytes before marker
	// stripping; reasoningBytes counts them after (what is published).
	reasoningReceivedBytes    int
	markersOpen, markersClose int
	markerKinds               string
}

func (o *streamObservation) setReasoningMarkers(open, close int, kinds string) {
	o.markersOpen, o.markersClose, o.markerKinds = open, close, kinds
}

func newStreamObservation() *streamObservation {
	return &streamObservation{textHash: sha256.New(), reasoningHash: sha256.New()}
}

func (o *streamObservation) addText(value string) {
	_, _ = o.textHash.Write([]byte(value))
	o.textBytes += len(value)
}

func (o *streamObservation) addReasoning(value string) {
	_, _ = o.reasoningHash.Write([]byte(value))
	o.reasoningBytes += len(value)
}

func (o *streamObservation) observeDoneReason(reason string, present bool, kind string) {
	o.doneFrameSeen = true
	o.doneReasonPresent = present
	o.doneReason = reason
	o.doneReasonKind = kind
}

func (o *streamObservation) log(log *slog.Logger, result seam.DispatchOutcome) {
	assistantTextBytes, assistantTextHash, assistantReasoningBytes, assistantReasoningHash := assistantContentDigests(result.AssistantContent)
	textValue, textOmitted, textLength := boundedDoneReason(o.doneReason)
	remaining := remainingMarkers(result.AssistantContent)
	attrs := []any{
		"receipt", true,
		"done_frame_seen", o.doneFrameSeen,
		"done_reason_present", o.doneReasonPresent,
		"done_reason_kind", o.doneReasonKind,
		"done_reason", textValue,
		"done_reason_value_omitted", textOmitted,
		"done_reason_bytes", textLength,
		"provider_decoded_text_bytes_before_publication", o.textBytes,
		"provider_decoded_text_sha256_before_publication", hex.EncodeToString(o.textHash.Sum(nil)),
		"provider_decoded_reasoning_bytes_before_publication", o.reasoningBytes,
		"provider_decoded_reasoning_sha256_before_publication", hex.EncodeToString(o.reasoningHash.Sum(nil)),
		"provider_received_reasoning_bytes_before_stripping", o.reasoningReceivedBytes,
		"reasoning_control_markers_stripped", o.markersOpen + o.markersClose,
		"reasoning_control_marker_kinds", o.markerKinds,
		"control_markers_remaining", remaining,
		"final_assistant_content_present", result.AssistantContent != nil,
		"final_assistant_text_bytes", assistantTextBytes,
		"final_assistant_text_sha256", hex.EncodeToString(assistantTextHash),
		"final_assistant_reasoning_bytes", assistantReasoningBytes,
		"final_assistant_reasoning_sha256", hex.EncodeToString(assistantReasoningHash),
		"mapped_stop_reason", result.StopReason,
		// tool_calls_received pairs with done_reason: a "tool_calls" final
		// frame whose calls arrived on earlier frames still completes as a
		// tool turn, and this count is what proves the turn carried them.
		"tool_calls_received", len(result.ToolCalls),
	}
	log.Debug("ollama stream observation", attrs...)
}

func decodeDoneReason(raw []byte) (string, bool, string, error) {
	if len(raw) == 0 {
		return "", false, "absent", nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", true, "null", nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", true, "invalid", err
	}
	return value, true, "string", nil
}

func assistantContentDigests(content *seam.Content) (int, []byte, int, []byte) {
	if content == nil {
		return 0, sha256.New().Sum(nil), 0, sha256.New().Sum(nil)
	}
	text, reasoning := sha256.New(), sha256.New()
	var textBytes, reasoningBytes int
	for _, block := range content.Blocks {
		switch block.Type {
		case seam.ContentBlockText:
			_, _ = text.Write([]byte(block.Text))
			textBytes += len(block.Text)
		case seam.ContentBlockReasoning:
			_, _ = reasoning.Write([]byte(block.Text))
			reasoningBytes += len(block.Text)
		}
	}
	return textBytes, text.Sum(nil), reasoningBytes, reasoning.Sum(nil)
}

func boundedDoneReason(value string) (string, bool, int) {
	if len(value) > 64 || !utf8.ValidString(value) {
		return "omitted", true, len(value)
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '_' && r != '-' && r != '.' {
			return "omitted", true, len(value)
		}
	}
	return value, false, len(value)
}

// remainingMarkers counts control markers still present in the published
// reasoning and content text. Counts only; never the text.
func remainingMarkers(content *seam.Content) slog.Value {
	var ro, rc, co, cc int
	if content != nil {
		for _, block := range content.Blocks {
			o, c := countMarkers(block.Text)
			switch block.Type {
			case seam.ContentBlockReasoning:
				ro, rc = ro+o, rc+c
			case seam.ContentBlockText:
				co, cc = co+o, cc+c
			}
		}
	}
	return slog.GroupValue(slog.Int("reasoning_channel_open", ro), slog.Int("reasoning_channel_close", rc),
		slog.Int("content_channel_open", co), slog.Int("content_channel_close", cc))
}
