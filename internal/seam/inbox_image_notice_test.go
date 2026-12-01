package seam

import (
	"fmt"
	"strings"
	"testing"
)

func TestInboxContentCoalescesHostImageFailuresAndBoundsTheNote(t *testing.T) {
	items := make([]InboxItem, 12)
	for i := range items {
		items[i] = InboxItem{Origin: InboxOriginWake, SourceRef: "Host", Content: TextContent(
			fmt.Sprintf("Host: the operator did not see image digest-%02d (tool): decode failed", i))}
	}
	items = append(items, InboxItem{Origin: InboxOriginOperator, Content: TextContent("please continue")})
	content := InboxContent(items)
	var hostNotes int
	var note string
	for _, block := range content.Blocks {
		if strings.HasPrefix(block.Text, "Host: the operator did not see these images:") {
			hostNotes++
			note = block.Text
		}
	}
	if hostNotes != 1 || !strings.Contains(note, "digest-09") || strings.Contains(note, "digest-10") || !strings.Contains(note, "and 2 more") {
		t.Fatalf("coalesced host note count=%d text=%q", hostNotes, note)
	}
	if content.Blocks[len(content.Blocks)-1].Text != "please continue" {
		t.Fatalf("operator input was lost or reordered: %+v", content.Blocks)
	}
}
