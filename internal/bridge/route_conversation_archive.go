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
	SchemaConversationArchive   = "gormlin.conversation.archive.v1"
	SchemaConversationUnarchive = "gormlin.conversation.unarchive.v1"
	SchemaConversationDelete    = "gormlin.conversation.delete.v1"
	SchemaConversationArchived  = "gormlin.conversation.archived.v1"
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
