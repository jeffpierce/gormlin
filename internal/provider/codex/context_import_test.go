package codex

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A bounded import keeps the opening exchange and the newest ones, counts
// images from what is actually sent, and tells the user and the model the
// same numbers. An earlier notice in history never reaches Codex again.
func TestBoundedImportPinsFirstExchangeAndCountsWhatIsSent(t *testing.T) {
	filler := strings.Repeat("x", 4000) // about 1000 tokens per message
	entries := []seam.TranscriptEntry{{MessageID: "m0", Input: seam.TextContent("TASK: build the parser"),
		Response: &seam.Content{Blocks: []seam.ContentBlock{testImageBlock([]byte("first screenshot"))}}}}
	for i := 1; i <= 8; i++ {
		entries = append(entries, seam.TranscriptEntry{MessageID: seam.OpaqueID("m" + string(rune('0'+i))),
			Input:    seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: filler}, testImageBlock([]byte{byte(i), 1, 2})}},
			Response: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: filler}}}})
	}
	entries[8].Response.Blocks = append([]seam.ContentBlock{{Type: seam.ContentBlockText, Text: "> **Codex context:** stale\n\n",
		ProviderItemID: hostNoticeItemPrefix + "old"}}, entries[8].Response.Blocks...)
	budget := newImportBudget(12000, "test") // 6000-token history budget
	inputs, report, err := buildBoundedContextInputs(context.Background(), seam.Transcript{Entries: entries},
		seam.TextContent("next"), true, budget, codexFrameBytes)
	if err != nil {
		t.Fatal(err)
	}
	text := inputs[0].Text
	notice := importNoticeText(importAnnouncement{mode: seam.ContinuationImport, reason: "selected_binding_changed", report: report})
	t.Logf("report: %+v", report)
	t.Logf("user sees: %s", notice)
	if !report.FirstEntryPinned || !strings.Contains(text, "TASK: build the parser") {
		t.Fatalf("first exchange was not pinned: %+v", report)
	}
	if report.KeptEntries+report.OmittedEntries != 9 || report.OmittedEntries == 0 {
		t.Fatalf("exchange counts do not add up: %+v", report)
	}
	if report.ImagesKept != len(inputs)-1 || report.ImagesKept+report.ImagesOmitted != 9 {
		t.Fatalf("image counts are not what was sent: kept=%d omitted=%d image inputs=%d", report.ImagesKept, report.ImagesOmitted, len(inputs)-1)
	}
	if strings.Contains(text, "Codex context:** stale") {
		t.Fatal("an earlier host notice was re-sent to Codex")
	}
	if !strings.Contains(notice, "the first exchange and the newest") || !strings.Contains(text, "the conversation's first exchange and the newest") {
		t.Fatalf("notice and history note disagree with the pin:\nnotice=%s", notice)
	}
}
