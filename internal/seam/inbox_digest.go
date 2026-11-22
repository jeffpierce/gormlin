package seam

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ChildResultDigest is the one header block a batch of two or more child
// results opens with: each result's ids, outcome and final-text state, in the
// batch's order, so the parent sees at once what arrived together. Every
// result still follows in full under its own "Message from" line; the digest
// adds a list and removes nothing. It reads the item's own envelope, in the
// stored or the compact provider shape, and never the report text.
func ChildResultDigest(items []InboxItem) (ContentBlock, bool) {
	var lines []string
	for _, item := range items {
		if item.ChildResult == nil {
			continue
		}
		lines = append(lines, childDigestLine(len(lines)+1, item))
	}
	if len(lines) < 2 {
		return ContentBlock{}, false
	}
	head := fmt.Sprintf("%d child results delivered together, in arrival order. Each full result follows below under its own \"Message from child result ...\" line.\n", len(lines))
	return ContentBlock{Type: ContentBlockText, Text: head + strings.Join(lines, "")}, true
}

// childDigestFacts is the part of a child-result envelope the digest names.
// The compact provider view omits final_text when the answer is present.
type childDigestFacts struct {
	Observation struct {
		Outcome   string `json:"outcome"`
		FinalText string `json:"final_text"`
		Child     struct {
			ConversationID string `json:"conversation_id"`
		} `json:"child"`
		Transcript struct {
			FinalText string `json:"final_text"`
		} `json:"transcript"`
	} `json:"observation"`
}

func childDigestLine(n int, item InboxItem) string {
	var facts childDigestFacts
	for _, block := range item.Content.Blocks {
		if block.Type == ContentBlockText && json.Unmarshal([]byte(block.Text), &facts) == nil {
			break
		}
	}
	obs := facts.Observation
	finalText := obs.FinalText
	if finalText == "" {
		finalText = obs.Transcript.FinalText
	}
	if finalText == "" {
		finalText = "present"
	}
	outcome := obs.Outcome
	if outcome == "" {
		outcome = "unknown"
	}
	return fmt.Sprintf("%d. result_id=%s inbox_item=%s outcome=%s final_text=%s child_conversation_id=%s\n",
		n, item.ChildResult.ResultID, item.ItemID, outcome, finalText, obs.Child.ConversationID)
}
