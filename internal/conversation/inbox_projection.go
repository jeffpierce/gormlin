package conversation

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func hydrateInboxLinksTx(ctx context.Context, tx catalogReader, links []seam.WorkingTurnControlLink) error {
	for index := range links {
		if links[index].InboxItemID == "" {
			continue
		}
		var raw string
		if err := tx.QueryRow(ctx, "SELECT state,"+inboxProvenanceColumn+" FROM conversation_inbox WHERE item_id=?", links[index].InboxItemID).Scan(&links[index].InboxDeliveryState, &raw); err != nil {
			return err
		}
		links[index].InboxProvenance = inboxProvenance(raw, links[index].InboxItemID)
	}
	return nil
}
