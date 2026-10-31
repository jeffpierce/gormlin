package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// hydrateInboxLinks adds the current delivery state of each linked inbox item.
func hydrateInboxLinks(_ context.Context, links []seam.WorkingTurnControlLink) error {
	f := processFlight
	f.mu.Lock()
	defer f.mu.Unlock()
	for index := range links {
		if links[index].InboxItemID == "" {
			continue
		}
		r := f.inbox[links[index].InboxItemID]
		if r == nil {
			return conversationMissing("inbox_item_missing")
		}
		links[index].InboxDeliveryState = r.item.State
		links[index].InboxProvenance = f.provenanceLocked(r.item.ItemID)
	}
	return nil
}
