package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// noticeInboxRefusal shows a named admission refusal of queued input where the
// user is looking. Inbox sends discard Send's error events, and the failed
// chip shows only the cause code, so the refusal's fixed sentence is recorded
// as a conversation notice anchored to the refused item. A refusal without a
// named reason keeps its existing chip-only presentation.
func (a *Authority) noticeInboxRefusal(coord seam.AttachmentCoordinate, ids []seam.OpaqueID, err error) {
	var typed seam.TypedError
	if !errors.As(err, &typed) || len(ids) == 0 {
		return
	}
	sentence, named := outcome.RefusalMessage(typed.UnderlyingCause.Reason)
	if !named {
		return
	}
	if typed.UnderlyingCause.Reason == reasonImageInputNotAccepted && typed.Message != "" {
		sentence = typed.Message // the same refusal with the selected model named
	}
	log := a.log.With("module", "message", "conversation_id", coord.ConversationID, "item_id", ids[0],
		"item_count", len(ids), "code", typed.Code, "cause_type", typed.UnderlyingCause.Type,
		"cause_reason", typed.UnderlyingCause.Reason, "receipt", true)
	store, ok := a.store.(seam.ConversationNoticeStore)
	switch {
	case !ok:
		log.Warn("message: inbox input refused", "notice", "not_shown", "notice_reason", "notice_store_unavailable")
		return
	case coord.Endpoint.EndpointID == "":
		log.Warn("message: inbox input refused", "notice", "not_shown", "notice_reason", "no_page_endpoint")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	recorded, recordErr := store.RecordConversationNotice(ctx, coord, seam.ConversationNotice{
		Code: string(typed.Code), Message: sentence, AnchorOperationID: ids[0],
	}, ids[0])
	if recordErr != nil {
		log.Warn("message: inbox input refused", "notice", "not_shown", "notice_reason", "notice_record_failed",
			"notice_cause", recordErr)
		return
	}
	log.Warn("message: inbox input refused", "notice", "shown", "notice_id", recorded.NoticeID)
}
