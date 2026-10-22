package bridge

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SchemaConversationBranch copies a conversation's committed history through
// a chosen exchange into a new conversation (Branch, edit-and-resend and
// rewind in the shell). It is a catalog command like Duplicate.
const SchemaConversationBranch = "gormlin.conversation.branch.v1"

// branchTimeout replaces the 5 s catalog budget for this one command: a long
// history is one synced transcript append plus a few rows per exchange.
const branchTimeout = 30 * time.Second

func init() {
	schemaTable[KindCommand][SchemaConversationBranch] = struct{}{}
	schemaTable[KindReply][SchemaConversationBranch] = struct{}{}
}

func conversationBranchRequest(ctx context.Context, env Envelope, deps Deps) (any, error) {
	store, ok := deps.Conversations.(seam.ConversationBranchStore)
	if !ok {
		return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Branching conversations is unavailable in this host."}
	}
	var command seam.BranchConversationCommand
	if err := json.Unmarshal(env.Payload, &command); err != nil {
		return nil, seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "Malformed conversation branch request."}
	}
	command.Endpoint = *deps.Endpoint
	branchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), branchTimeout)
	defer cancel()
	return store.BranchConversation(branchCtx, command)
}
