package conversation

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/childreport"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// childResultDeliveryShape names the delivered payload shape so a reader of the
// parent's inbox item can tell a final-text-only delivery from the legacy full
// transcript delivery. The stored observation is never changed by this shape.
const childResultDeliveryShape = "final_text_only.v1"

// childTranscriptSummary is delivery-only. It tells the parent what the child
// produced, what was delivered, and where the full transcript still lives.
type childTranscriptSummary struct {
	Delivery           string                  `json:"delivery"`
	Elided             bool                    `json:"elided"`
	TranscriptBytes    int                     `json:"transcript_bytes"`
	Blocks             int                     `json:"transcript_blocks"`
	ToolCalls          int                     `json:"tool_calls"`
	ToolResults        int                     `json:"tool_results"`
	ReasoningBlocks    int                     `json:"reasoning_blocks"`
	TextBlocks         int                     `json:"text_blocks"`
	OtherBlocks        int                     `json:"other_blocks"`
	DeliveredBlocks    int                     `json:"delivered_blocks"`
	DeliveredBytes     int                     `json:"delivered_text_bytes"`
	FinalText          string                  `json:"final_text"`
	FinalTextTruncated bool                    `json:"final_text_truncated,omitempty"`
	FinalTextNote      string                  `json:"final_text_note,omitempty"`
	FullTranscript     childTranscriptLocation `json:"full_transcript"`
}

type childTranscriptLocation struct {
	ResultID            seam.OpaqueID `json:"result_id"`
	ChildConversationID seam.OpaqueID `json:"child_conversation_id"`
	HostQuerySchema     string        `json:"host_query_schema"`
	Note                string        `json:"note"`
}

// deliveredChildResult is the parent-inbox view of an observation. The embedded
// observation is a copy whose Response carries only the child's final text.
type deliveredChildResult struct {
	seam.ChildResultObservation
	Transcript childTranscriptSummary `json:"transcript"`
	// QuietTurns folds the results this child recorded without a wake since
	// its last wake into this delivery as a count.
	QuietTurns *childQuietFold `json:"quiet_turns,omitempty"`
}

const childFullTranscriptNote = "Full transcript not included; kept unchanged under this result_id and child conversation (operator: 'Open child conversation'; host: query the schema above)."

// logChildDeliveryShape records, at the decision point, what the child produced
// versus what the parent inbox item carries, why the final text is absent, and
// the wake decision. An absent final text is a by-design outcome of the child's
// turn, so it is an INFO receipt; the parent decides what to do with it.
func logChildDeliveryShape(s *Store, obs seam.ChildResultObservation, sum childTranscriptSummary, input seam.Content, decision childWakeDecision) {
	deliveredBytes := 0
	for _, b := range input.Blocks {
		deliveredBytes += len(b.Text)
	}
	attrs := []any{"module", "conversation", "result_id", obs.ResultID, "child_origin_id", obs.ChildWorkOriginID,
		"child_conversation_id", obs.Child.ConversationID, "parent_conversation_id", obs.Parent.ConversationID, "outcome", obs.Outcome,
		"transcript_blocks", sum.Blocks, "transcript_bytes", sum.TranscriptBytes, "tool_calls", sum.ToolCalls, "tool_results", sum.ToolResults,
		"reasoning_blocks", sum.ReasoningBlocks, "delivered_blocks", sum.DeliveredBlocks, "delivered_text_bytes", sum.DeliveredBytes,
		"delivered_input_bytes", deliveredBytes, "final_text", sum.FinalText, "wake", decision.Wake, "wake_reason", decision.Reason}
	if sum.FinalText == "absent" {
		effect := "the parent wake carries no final text from the child"
		if !decision.Wake {
			effect = "no parent wake: the child's own work is still outstanding"
		}
		s.log.Info("conversation.child.result_final_text_absent", append(attrs, "cause", sum.FinalTextNote, "effect", effect)...)
		return
	}
	s.log.Info("conversation.child.result_delivery_shaped", attrs...)
}

// shapeChildDelivery returns a copy of obs carrying only the text blocks of the
// child's last assistant turn plus the elision summary. The Response of a
// provider result is one flat assistant row (text interleaved with tool_use and
// tool_result blocks), so the last turn is everything after the last tool block.
func shapeChildDelivery(obs seam.ChildResultObservation) deliveredChildResult {
	sum := childTranscriptSummary{Delivery: childResultDeliveryShape, FinalText: "absent",
		FullTranscript: childTranscriptLocation{ResultID: obs.ResultID, ChildConversationID: obs.Child.ConversationID,
			HostQuerySchema: "gormlin.conversation.child-result-observation.v1", Note: childFullTranscriptNote}}
	var final []seam.ContentBlock
	var transcriptBlocks []seam.ContentBlock
	if obs.Response != nil {
		if raw, err := json.Marshal(obs.Response); err == nil {
			sum.TranscriptBytes = len(raw)
		}
		transcriptBlocks = obs.Response.Blocks
	}
	sum.Blocks = len(transcriptBlocks)
	for _, b := range transcriptBlocks {
		switch b.Type {
		case seam.ContentBlockToolUse:
			sum.ToolCalls++
		case seam.ContentBlockToolResult:
			sum.ToolResults++
		case seam.ContentBlockReasoning:
			sum.ReasoningBlocks++
		case seam.ContentBlockText:
			sum.TextBlocks++
		default:
			sum.OtherBlocks++
		}
	}
	var reportBlocks []seam.ContentBlock
	if obs.FinalAssistantReport != nil {
		// Qualified report references are authoritative. Unavailable or broken
		// references never fall back to commentary or transcript ordering.
		if obs.FinalAssistantContent != nil {
			reportBlocks = obs.FinalAssistantContent.Blocks
		}
	} else {
		// Compatibility only for observations captured before report references.
		reportBlocks = transcriptBlocks
	}
	start := 0
	if obs.FinalAssistantReport == nil {
		for i, b := range reportBlocks {
			if b.Type == seam.ContentBlockToolUse || b.Type == seam.ContentBlockToolResult {
				start = i + 1
			}
		}
	}
	for _, b := range reportBlocks[start:] {
		if b.Type == seam.ContentBlockText && b.Text != "" {
			final = append(final, seam.ContentBlock{Type: seam.ContentBlockText, Text: b.Text})
			sum.DeliveredBytes += len(b.Text)
		}
	}
	hasText := false
	for _, b := range final {
		hasText = hasText || strings.TrimSpace(b.Text) != ""
	}
	if !hasText {
		final, sum.DeliveredBytes = nil, 0
	} else {
		var joined strings.Builder
		for _, b := range final {
			joined.WriteString(b.Text)
		}
		bounded, truncated := childreport.BoundUTF8(joined.String(), childreport.MaxReportBytes)
		sum.FinalTextTruncated = truncated
		if truncated {
			final = []seam.ContentBlock{{Type: seam.ContentBlockText, Text: bounded}}
			sum.DeliveredBytes = len(bounded)
			sum.FinalTextNote = "The final report was truncated at 32 KiB; use full_transcript.result_id and child_conversation_id to retrieve the complete child result."
		}
	}
	sum.DeliveredBlocks = len(final)
	sum.Elided = sum.Blocks > sum.DeliveredBlocks
	switch {
	case hasText && obs.Outcome == seam.OutcomeCompleted:
		sum.FinalText = "present"
	case hasText:
		sum.FinalText = "partial"
		sum.FinalTextNote = "The child did not complete (outcome " + string(obs.Outcome) + "). The text shown is the retained report content; it is not a finished answer."
	case obs.Response == nil:
		sum.FinalTextNote = "The child reported no assistant content at all (outcome " + string(obs.Outcome) + "); see error/hold."
	case obs.FinalAssistantReport != nil:
		sum.FinalTextNote = "The canonical child result has no qualified final assistant report; the complete transcript remains available in the child conversation."
	default:
		sum.FinalTextNote = "The child's last assistant turn contained no text (outcome " + string(obs.Outcome) + "); it ended on a tool call or reasoning only. This is not a successful answer."
	}
	out := obs
	out.Response = nil
	out.FinalAssistantReport = nil
	out.FinalAssistantContent = nil
	if hasText {
		out.Response = &seam.Content{Blocks: final}
	}
	return deliveredChildResult{ChildResultObservation: out, Transcript: sum}
}
