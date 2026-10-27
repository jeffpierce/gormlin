package conversation

import (
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Transitional wave B: the row shape another leaf's transcript_inbox.go still
// scans. Nothing in this package stores or reads inbox rows any more; wave C
// deletes this file with that caller.
const inboxColumns = "item_id,conversation_id,origin,transport,source_ref,content_json,send_json,state,revision,created_at,operation_id,boundary,sequence,cause,arrival_sequence,edited_by,interrupt_operation_id," + inboxProvenanceColumn

func scanInbox(row frameScanner) (item seam.InboxItem, err error) {
	var content, send, created, provenance string
	err = row.Scan(&item.ItemID, &item.ConversationID, &item.Origin, &item.Transport, &item.SourceRef, &content, &send,
		&item.State, &item.Revision, &created, &item.OperationID, &item.Boundary, &item.Sequence, &item.Cause, &item.ArrivalSequence, &item.EditedBy, &item.InterruptOperationID, &provenance)
	if err != nil {
		return
	}
	if err = json.Unmarshal([]byte(content), &item.Content); err != nil {
		return
	}
	if send != "null" {
		item.Send = &seam.SendCommand{}
		err = json.Unmarshal([]byte(send), item.Send)
	}
	if err == nil {
		item.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	}
	item.Provenance = inboxProvenance(provenance, item.ItemID)
	return
}
