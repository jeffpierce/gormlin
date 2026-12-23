package conversation

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/childreport"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const childFullTranscriptNote = "Full transcript not included; kept unchanged under this result_id and child conversation (operator: 'Open child conversation'; host: query the schema above with include_run)."

// logChildDeliveryShape records, at the decision point, what the child produced
// versus what the parent inbox item carries, why the final text is absent, and
// the wake decision. An absent final text is a by-design outcome of the child's
// turn, so it is an INFO receipt; the parent decides what to do with it.
func logChildDeliveryShape(s *Store, obs seam.ChildResultObservation, sum seam.ChildTranscriptSummary, input seam.Content, decision childWakeDecision) {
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
			if decision.Reason == quietReasonTaskOpen {
				effect = "no parent wake: the Jobs task goes on in another turn"
			}
			if decision.Reason == quietReasonSteered {
				effect = "no parent wake: the steer that cut the turn opens the child's next one"
			}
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
func shapeChildDelivery(obs seam.ChildResultObservation) seam.ChildResultDelivery {
	sum := seam.ChildTranscriptSummary{Delivery: seam.ChildResultDeliveryShape, FinalText: "absent",
		FullTranscript: seam.ChildTranscriptLocation{ResultID: obs.ResultID, ChildConversationID: obs.Child.ConversationID,
			HostQuerySchema: "gormlin.conversation.child-result-observation.v1", Note: childFullTranscriptNote}}
	var final []seam.ContentBlock
	var transcriptBlocks []seam.ContentBlock
	responseHeld := obs.Response != nil
	if obs.Response != nil {
		transcriptBlocks = obs.Response.Blocks
	}
	if k := obs.ResponseKept; k != nil {
		// The run is in the child's transcript; the counts were taken when it was cut
		// out of the result, and what Response still holds is the final segment.
		responseHeld = true
		sum.TranscriptBytes, sum.Blocks, sum.ToolCalls, sum.ToolResults = k.Bytes, k.Blocks, k.ToolCalls, k.ToolResults
		sum.ReasoningBlocks, sum.TextBlocks, sum.OtherBlocks = k.ReasoningBlocks, k.TextBlocks, k.OtherBlocks
	} else {
		if obs.Response != nil {
			if raw, err := json.Marshal(obs.Response); err == nil {
				sum.TranscriptBytes = len(raw)
			}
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
	imageCount := 0
	for _, b := range reportBlocks[start:] {
		if b.Type == seam.ContentBlockText && b.Text != "" {
			final = append(final, seam.ContentBlock{Type: seam.ContentBlockText, Text: b.Text})
			sum.DeliveredBytes += len(b.Text)
		} else if b.Type == seam.ContentBlockImage {
			// Carry only bounded immutable image references, never raw media or
			// provider continuation state, with the selected final report.
			images := childreport.ImageReferences(seam.Content{Blocks: []seam.ContentBlock{b}})
			if len(images) > 0 && imageCount < childreport.MaxReportImages {
				final = append(final, images[0])
				imageCount++
			}
		}
	}
	hasText := false
	for _, b := range final {
		hasText = hasText || strings.TrimSpace(b.Text) != ""
	}
	if !hasText {
		// Whitespace is not a final answer, but an image reference is still
		// report content if the no-text fan-in rule ultimately wakes the parent.
		images := childreport.ImageReferences(seam.Content{Blocks: final})
		final, sum.DeliveredBytes = images, 0
	} else {
		var joined strings.Builder
		for _, b := range final {
			joined.WriteString(b.Text)
		}
		bounded, truncated := childreport.BoundUTF8(joined.String(), childreport.MaxReportBytes)
		sum.FinalTextTruncated = truncated
		if truncated {
			// Preserve relative image positions while limiting the total text.
			remaining := len(bounded)
			boundedBlocks := make([]seam.ContentBlock, 0, len(final))
			for _, block := range final {
				if block.Type != seam.ContentBlockText {
					boundedBlocks = append(boundedBlocks, block)
					continue
				}
				if remaining == 0 {
					continue
				}
				part, _ := childreport.BoundUTF8(block.Text, remaining)
				if part != "" {
					boundedBlocks = append(boundedBlocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: part})
					remaining -= len(part)
				}
			}
			final = boundedBlocks
			sum.DeliveredBytes = len(bounded)
			sum.FinalTextNote = "The final report was truncated at 32 KiB; use full_transcript.result_id and child_conversation_id to retrieve the complete child result."
		}
	}
	sum.DeliveredBlocks = len(final)
	sum.Elided = sum.Blocks > sum.DeliveredBlocks
	switch {
	case obs.Source.Kind == childSourceAdmission:
		sum.FinalTextNote = "An earlier child dispatch was not admitted; see its recorded error or hold. This decision does not establish the child's later state."
	case hasText && obs.Outcome == seam.OutcomeCompleted:
		sum.FinalText = "present"
	case hasText:
		sum.FinalText = "partial"
		sum.FinalTextNote = "The child did not complete (outcome " + string(obs.Outcome) + "). The text shown is the retained report content; it is not a finished answer."
	case !responseHeld:
		sum.FinalTextNote = "The child reported no assistant content at all (outcome " + string(obs.Outcome) + "); see error/hold."
	case obs.FinalAssistantReport != nil:
		sum.FinalTextNote = "The canonical child result has no final assistant text; the complete transcript remains available in the child conversation."
	default:
		sum.FinalTextNote = "The child's last assistant turn contained no text (outcome " + string(obs.Outcome) + "); it ended on a tool call or reasoning only. This is not a successful answer."
	}
	out := obs
	out.Response, out.ResponseKept = nil, nil
	out.FinalAssistantReport = nil
	out.FinalAssistantContent = nil
	if len(final) > 0 {
		out.Response = &seam.Content{Blocks: final}
	}
	return seam.ChildResultDelivery{ChildResultObservation: out, Transcript: sum}
}
