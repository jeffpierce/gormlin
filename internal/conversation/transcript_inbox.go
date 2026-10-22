package conversation

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func attachTranscriptInboxTx(ctx context.Context, tx *ledger.ReadTx, conversationID string, messages []Message) error {
	for index := range messages {
		if messages[index].Role != "user" {
			continue
		}
		rows, err := tx.Query(ctx, "SELECT "+inboxColumns+` FROM conversation_inbox WHERE conversation_id=? AND boundary='next_turn'
 AND operation_id IN (SELECT operation_id FROM dispatch_intents WHERE conversation_id=? AND json_extract(accepted_json,'$.message_id')=?)
 ORDER BY CASE WHEN origin='operator' THEN 0 ELSE 1 END,arrival_sequence`, conversationID, conversationID, messages[index].MessageID)
		if err != nil {
			return err
		}
		var items []seam.InboxItem
		for rows.Next() {
			item, e := scanInbox(rows)
			if e != nil {
				rows.Close()
				return e
			}
			item.Send = nil
			items = append(items, item)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		messages[index].InboxItems = items
	}
	return nil
}
