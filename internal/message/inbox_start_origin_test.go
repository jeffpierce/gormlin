package message

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestInboxBatchKeepsOperatorOriginWhenHostNoteIsCoalesced(t *testing.T) {
	items := []seam.InboxItem{
		{Origin: seam.InboxOriginWake, SourceRef: "Host", Content: seam.TextContent("Host: image failure")},
		{Origin: seam.InboxOriginOperator, Content: seam.TextContent("continue")},
	}
	if !inboxBatchHasOperator(items) {
		t.Fatal("operator message stopped counting when a host note shared the batch")
	}
	if inboxBatchHasOperator(items[:1]) {
		t.Fatal("host-only batch was classified as operator input")
	}
}
