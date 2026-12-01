package message

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestInboxBatchKeepsOperatorOriginWhenHostNoteIsCoalesced(t *testing.T) {
	items := []seam.InboxItem{
		{Origin: seam.InboxOriginWake, SourceRef: "Host", Content: seam.TextContent("Host: the operator did not see image aaaa (generated) on desktop: decode")},
		{Origin: seam.InboxOriginOperator, Content: seam.TextContent("continue")},
	}
	if !inboxBatchHasOperator(items) {
		t.Fatal("operator message stopped counting when a host note shared the batch")
	}
	if inboxBatchHasOperator(items[:1]) {
		t.Fatal("host-only batch was classified as operator input")
	}
}

func TestInboxBatchOperatorOriginRejectsOtherMixedProvenance(t *testing.T) {
	operator := seam.InboxItem{Origin: seam.InboxOriginOperator, Content: seam.TextContent("continue")}
	child := seam.InboxItem{Origin: seam.InboxOriginAgent, ChildResult: &seam.InboxChildResult{Kind: seam.InboxChildResultV1, ResultID: "result"}}
	if inboxBatchHasOperator([]seam.InboxItem{operator, child}) {
		t.Fatal("operator plus child result was classified as operator input")
	}
	if inboxBatchHasOperator([]seam.InboxItem{operator, {Origin: seam.InboxOriginJob}}) {
		t.Fatal("operator plus job wake was classified as operator input")
	}
}
