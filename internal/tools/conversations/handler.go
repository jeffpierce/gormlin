package conversations

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// listBound is the maximum conversations one list page returns.
const listBound = 100

type Config struct {
	Lifetime context.Context
	Catalog  seam.ConversationCatalogStore
	Archive  seam.ConversationArchiveStore
	Routes   interface {
		ReadAgentRoute(context.Context, seam.OpaqueID) (seam.StandingRoute, error)
	}
	Log *slog.Logger
}

type request struct {
	Cursor          string         `json:"cursor"`
	Action          string         `json:"action"`
	ConversationID  seam.OpaqueID  `json:"conversation_id"`
	StandingAgentID *seam.OpaqueID `json:"standing_agent_id"`
}

type listRow struct {
	ConversationID  seam.OpaqueID `json:"conversation_id"`
	StandingAgentID seam.OpaqueID `json:"standing_agent_id"`
	Title           string        `json:"title"`
	CreatedAt       time.Time     `json:"created_at"`
	IsAgentMain     bool          `json:"is_current_agent_main"`
	SpawnedChild    bool          `json:"spawned_child"`
}

type listReply struct {
	Conversations []listRow `json:"conversations"`
	NextCursor    *string   `json:"next_cursor,omitempty"`
	More          bool      `json:"more"`
}

// Handler reads Main coordinates and manages saved conversations.
func Handler(cfg Config) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		var p request
		if err := json.Unmarshal(call.Arguments, &p); err != nil {
			return errorResult("Check the agents tool schema for the conversation action and its arguments."), nil
		}
		if p.Action == "main" {
			return readMain(ctx, cfg, call.ID, p.StandingAgentID)
		}
		if cfg.Lifetime == nil || cfg.Lifetime.Err() != nil || cfg.Catalog == nil || cfg.Archive == nil {
			return errorResult("Conversation management is unavailable."), nil
		}
		switch p.Action {
		case "list":
			page, err := cfg.Catalog.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: listBound, Cursor: p.Cursor})
			if err != nil {
				return errorResult("Conversations could not be listed: " + err.Error()), nil
			}
			reply := listReply{Conversations: make([]listRow, 0, len(page.Conversations)), More: page.NextCursor != nil, NextCursor: page.NextCursor}
			for _, c := range page.Conversations {
				reply.Conversations = append(reply.Conversations, listRow{ConversationID: c.ConversationID,
					StandingAgentID: c.StandingAgentID, Title: c.Title, CreatedAt: c.CreatedAt, IsAgentMain: c.IsCurrentAgentMain, SpawnedChild: c.SpawnedChild})
			}
			return tools.JSONResult(reply)
		case "archived":
			var list seam.ArchivedConversationList
			var err error
			if pager, ok := cfg.Archive.(seam.ConversationArchivePager); ok {
				list, err = pager.ListArchivedConversationPage(ctx, p.Cursor)
			} else if p.Cursor != "" {
				return errorResult("Archive pagination is unavailable."), nil
			} else {
				list, err = cfg.Archive.ListArchivedConversations(ctx)
			}
			if err != nil {
				return errorResult("Archived conversations could not be listed: " + err.Error()), nil
			}
			return tools.JSONResult(list)
		case "archive", "unarchive", "delete":
			if p.ConversationID == "" {
				return errorResult(p.Action + " needs a conversation_id."), nil
			}
			exec := tools.ExecutionContextFrom(ctx)
			// The asking reply is named so an archive or delete of the conversation it is writing into applies
			// after it finishes instead of waiting on itself.
			cmd := seam.ConversationArchiveCommand{ConversationID: p.ConversationID, By: string(exec.StandingAgentID), ActingOperationID: exec.OperationID}
			var (
				reply seam.ConversationArchiveReply
				err   error
			)
			switch p.Action {
			case "archive":
				reply, err = cfg.Archive.ArchiveConversation(ctx, cmd)
			case "unarchive":
				reply, err = cfg.Archive.UnarchiveConversation(ctx, cmd)
			default:
				reply, err = cfg.Archive.DeleteConversation(ctx, cmd)
			}
			if err != nil {
				return errorResult(err.Error()), nil
			}
			return tools.JSONResult(reply)
		}
		return errorResult("Choose conversation_main, conversation_list, conversation_archived, conversation_archive, conversation_unarchive or conversation_delete."), nil
	}
}

func errorResult(message string) tools.ToolResult {
	result := tools.TextResult(message)
	result.IsError = true
	return result
}
