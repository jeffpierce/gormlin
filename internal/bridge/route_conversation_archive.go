package bridge

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Archiving moves a conversation's transcript into transcripts/archive/;
// delete removes the file. From the window these are always the operator's.
const (
	SchemaConversationArchive   = seam.SchemaConversationArchive
	SchemaConversationUnarchive = seam.SchemaConversationUnarchive
	SchemaConversationDelete    = seam.SchemaConversationDelete
	SchemaConversationArchived  = seam.SchemaConversationArchived
)

func init() {
	for _, schema := range []string{SchemaConversationArchive, SchemaConversationUnarchive, SchemaConversationDelete} {
		schemaTable[KindCommand][schema] = struct{}{}
		schemaTable[KindReply][schema] = struct{}{}
	}
	schemaTable[KindQuery][SchemaConversationArchived] = struct{}{}
	schemaTable[KindReply][SchemaConversationArchived] = struct{}{}
}

func isConversationArchiveSchema(schema string) bool {
	switch schema {
	case SchemaConversationArchive, SchemaConversationUnarchive, SchemaConversationDelete, SchemaConversationArchived:
		return true
	}
	return false
}

func conversationArchiveRequest(ctx context.Context, env Envelope, deps Deps, log *slog.Logger) (any, error) {
	store, ok := deps.Conversations.(seam.ConversationArchiveStore)
	if !ok {
		return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Archiving conversations is unavailable in this host."}
	}
	if env.SchemaVersion == SchemaConversationArchived {
		var query struct {
			Cursor string `json:"cursor"`
		}
		if err := json.Unmarshal(env.Payload, &query); err != nil {
			return nil, seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "Archive page request is invalid."}
		}
		if pager, ok := store.(seam.ConversationArchivePager); ok {
			return pager.ListArchivedConversationPage(ctx, query.Cursor)
		}
		if query.Cursor != "" {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Archive pagination is unavailable in this host."}
		}
		return store.ListArchivedConversations(ctx)
	}
	var command seam.ConversationArchiveCommand
	if err := json.Unmarshal(env.Payload, &command); err != nil || command.ConversationID == "" {
		return nil, seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "Archive requests name one conversation_id."}
	}
	command.By = "operator"
	log.Info("conversation archive request", "module", "bridge", "schema", env.SchemaVersion, "conversation_id", command.ConversationID)
	switch env.SchemaVersion {
	case SchemaConversationArchive:
		return store.ArchiveConversation(ctx, command)
	case SchemaConversationUnarchive:
		return store.UnarchiveConversation(ctx, command)
	default:
		return store.DeleteConversation(ctx, command)
	}
}
