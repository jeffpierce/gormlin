package conversation

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestContinuationInboxRaceUsesSharedRefreshSignal(t *testing.T) {
	first := seam.InboxItem{ItemID: "pending-1", State: "pending", Revision: 1, Content: seam.TextContent("first")}
	if err := validatePendingInboxSnapshot([]seam.InboxItem{first}, []seam.OpaqueID{first.ItemID}, []seam.InboxItem{first}); err != nil {
		t.Fatalf("unchanged batch rejected: %v", err)
	}

	cases := []struct {
		name    string
		current []seam.InboxItem
		ids     []seam.OpaqueID
		batch   []seam.InboxItem
	}{
		{name: "new arrival", current: []seam.InboxItem{first, {ItemID: "pending-2", State: "pending"}}, ids: []seam.OpaqueID{first.ItemID}, batch: []seam.InboxItem{first}},
		{name: "edited row", current: []seam.InboxItem{{ItemID: first.ItemID, State: "pending", Revision: 2, Content: seam.TextContent("edited")}}, ids: []seam.OpaqueID{first.ItemID}, batch: []seam.InboxItem{first}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validatePendingInboxSnapshot(tc.current, tc.ids, tc.batch)
			var typed seam.TypedError
			if !errors.As(err, &typed) || typed.Code != seam.CodeGenerationStale || typed.UnderlyingCause.Type != "inbox_batch_changed" {
				t.Fatalf("expected shared inbox refresh signal, got %#v", err)
			}
		})
	}
}
