package seam

// Schema names for conversation notice history.
const (
	SchemaNoticeRecord = "gormlin.conversation.notice.record.v1"
	SchemaNoticeList   = "gormlin.conversation.notice.list.v1"
)

// ConversationNoticeRecordRequest records one notice occurrence against the
// exact attachment that observed it.
type ConversationNoticeRecordRequest struct {
	AttachmentCoordinate
	Notice  ConversationNotice `json:"notice"`
	EventID OpaqueID           `json:"event_id"`
}

// ConversationNoticeListRequest reads the notice history of an attachment.
type ConversationNoticeListRequest struct {
	AttachmentCoordinate
}

// ConversationNoticeRecordReply is the notice as stored, with all occurrences.
type ConversationNoticeRecordReply struct {
	Notice ConversationNotice `json:"notice"`
}

// ConversationNoticeListReply is the stored notice history.
type ConversationNoticeListReply struct {
	Notices []ConversationNotice `json:"notices"`
}
