package bridge

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaNoticeRecord     = "gormlin.conversation.notice.record.v1"
	SchemaNoticeList       = "gormlin.conversation.notice.list.v1"
	SchemaInboxSubmit      = "gormlin.conversation.inbox.submit.v1"
	SchemaInboxEdit        = "gormlin.conversation.inbox.edit.v1"
	SchemaInboxRemove      = "gormlin.conversation.inbox.remove.v1"
	SchemaInboxList        = "gormlin.conversation.inbox.list.v1"
	SchemaConversationStop = "gormlin.conversation.stop.v1"
)

func init() {
	for _, schema := range []string{SchemaInboxSubmit, SchemaInboxEdit, SchemaInboxRemove, SchemaConversationStop, SchemaNoticeRecord} {
		schemaTable[KindCommand][schema] = struct{}{}
		schemaTable[KindReply][schema] = struct{}{}
	}
	schemaTable[KindQuery][SchemaInboxList] = struct{}{}
	schemaTable[KindReply][SchemaInboxList] = struct{}{}
	schemaTable[KindQuery][SchemaNoticeList] = struct{}{}
	schemaTable[KindReply][SchemaNoticeList] = struct{}{}
}

func isInboxSchema(schema string) bool {
	switch schema {
	case SchemaInboxSubmit, SchemaInboxEdit, SchemaInboxRemove, SchemaInboxList, SchemaConversationStop, SchemaNoticeRecord, SchemaNoticeList:
		return true
	}
	return false
}

type inboxAuthority interface {
	SubmitInbox(context.Context, seam.InboxSubmit) (seam.InboxItem, error)
	ResumeInbox(seam.AttachmentCoordinate)
	StopConversation(context.Context, seam.AttachmentCoordinate, seam.InboxStopIntent) (seam.CancelOutcome, error)
}

func conversationInboxRequest(ctx context.Context, env Envelope, deps Deps) (any, error) {
	if env.SchemaVersion == SchemaNoticeRecord || env.SchemaVersion == SchemaNoticeList {
		return conversationNoticeRequest(ctx, env, deps)
	}
	store, ok := deps.Store.(seam.InboxStore)
	authority, live := deps.Authority.(inboxAuthority)
	if !ok || !live {
		return nil, errors.New("conversation inbox is unavailable")
	}
	var request struct {
		seam.InboxSubmit
		ExpectedRevision int64                `json:"expected_revision"`
		Intent           seam.InboxStopIntent `json:"intent,omitempty"`
	}
	if err := json.Unmarshal(env.Payload, &request); err != nil {
		return nil, err
	}
	request.Endpoint = *deps.Endpoint
	coord := request.AttachmentCoordinate
	switch env.SchemaVersion {
	case SchemaInboxSubmit:
		item, err := authority.SubmitInbox(ctx, request.InboxSubmit)
		return map[string]any{"item": item}, err
	case SchemaInboxList:
		items, err := store.ListInbox(ctx, coord)
		if err == nil {
			authority.ResumeInbox(coord)
		}
		return map[string]any{"items": items}, err
	case SchemaInboxEdit, SchemaInboxRemove:
		item, err := store.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: coord, ItemID: request.ItemID,
			ExpectedRevision: request.ExpectedRevision, Content: request.Content}, env.SchemaVersion == SchemaInboxRemove)
		if err == nil {
			authority.ResumeInbox(coord)
		}
		return map[string]any{"item": item}, err
	case SchemaConversationStop:
		// Principal ownership is checked through the store, without requiring
		// an old operation-generation snapshot from the composer.
		if _, err := store.ListInbox(ctx, coord); err != nil {
			return nil, err
		}
		outcome, err := authority.StopConversation(ctx, coord, request.Intent)
		authority.ResumeInbox(coord)
		return map[string]any{"outcome": outcome}, err
	}
	return nil, errors.New("unsupported inbox request")
}

func conversationNoticeRequest(ctx context.Context, env Envelope, deps Deps) (any, error) {
	store, ok := deps.Store.(seam.ConversationNoticeStore)
	if !ok {
		return nil, errors.New("conversation notice history is unavailable")
	}
	var request struct {
		seam.AttachmentCoordinate
		Notice  seam.ConversationNotice `json:"notice"`
		EventID seam.OpaqueID           `json:"event_id"`
	}
	if err := json.Unmarshal(env.Payload, &request); err != nil {
		return nil, err
	}
	request.Endpoint = *deps.Endpoint
	if env.SchemaVersion == SchemaNoticeRecord {
		notice, err := store.RecordConversationNotice(ctx, request.AttachmentCoordinate, request.Notice, request.EventID)
		return map[string]any{"notice": notice}, err
	}
	notices, err := store.ListConversationNotices(ctx, request.AttachmentCoordinate)
	return map[string]any{"notices": notices}, err
}
