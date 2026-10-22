package conversation

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type conversationCursor struct {
	Revision       int64         `json:"revision"`
	CreatedAt      string        `json:"created_at"`
	ConversationID seam.OpaqueID `json:"conversation_id"`
}

func parseConversationCursor(raw string) (conversationCursor, error) {
	var c conversationCursor
	if raw == "" {
		return c, nil
	}
	if len(raw) > 2048 {
		return c, catalogError(seam.CodeCatalogStale, "cursor_invalid", "The catalog cursor is invalid; refresh the catalog.")
	}
	body, err := base64.RawURLEncoding.DecodeString(raw)
	if err == nil {
		err = json.Unmarshal(body, &c)
	}
	if err == nil {
		_, err = time.Parse(time.RFC3339Nano, c.CreatedAt)
	}
	if err != nil || c.Revision < 1 || c.ConversationID == "" {
		return c, catalogError(seam.CodeCatalogStale, "cursor_invalid", "The catalog cursor is invalid; refresh the catalog.")
	}
	return c, nil
}

// QueryConversations joins route, current heads and metadata in one read
// transaction. The cursor is a keyset coordinate within that exact revision.
func (s *Store) QueryConversations(ctx context.Context, query seam.ConversationCatalogQuery) (out seam.ConversationCatalog, err error) {
	out.Conversations = []seam.ConversationCatalogEntry{}
	limit := query.Limit
	if limit == 0 {
		limit = 25
	}
	if limit < 1 || limit > 100 {
		return out, catalogError(seam.CodeProtocolUnqualified, "catalog_limit", "Catalog page size must be between 1 and 100.")
	}
	cursor, err := parseConversationCursor(query.Cursor)
	if err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	out.Revision, err = catalogRevisionTx(ctx, tx)
	if err != nil {
		return out, err
	}
	if query.Cursor != "" && cursor.Revision != out.Revision {
		s.log.Info("conversation: catalog page refused", "module", "conversation", "reason", "catalog_revision_changed",
			"expected_revision", cursor.Revision, "catalog_revision", out.Revision)
		return out, catalogError(seam.CodeCatalogStale, "catalog_revision_changed", "The catalog changed; refresh from the first page.")
	}
	cursorSortKey := ""
	if query.Cursor != "" {
		cursorSortKey, err = catalogTimestampSortKey(cursor.CreatedAt)
		if err != nil {
			return out, catalogError(seam.CodeCatalogStale, "cursor_invalid", "The catalog cursor is invalid; refresh the catalog.")
		}
	}
	out.StandingRoute, err = routeTx(ctx, tx)
	if errors.Is(err, sql.ErrNoRows) {
		return out, catalogError(seam.CodeStandingRouteStale, "route_not_initialized", "The standing route has not been initialized.")
	}
	if err != nil {
		return out, err
	}
	if query.Cursor != "" {
		var exists int
		err = tx.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE conversation_id=? AND created_at=?`, string(cursor.ConversationID), cursor.CreatedAt).Scan(&exists)
		if err != nil {
			return out, err
		}
		if exists != 1 {
			return out, catalogError(seam.CodeCatalogStale, "cursor_anchor_missing", "The catalog cursor no longer names an exact row; refresh the catalog.")
		}
	}
	spawnedChildren, err := spawnedChildConversationIDsTx(ctx, tx)
	if err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, `WITH catalog_rows AS (
		SELECT c.conversation_id,c.standing_agent_id,h.head_id,h.generation,
			m.title,m.metadata_revision,m.root_conversation_id,m.parent_conversation_id,m.branch_head_id,
			c.created_at,`+catalogTimestampSortKeySQL+` AS created_sort_key
		FROM conversations c JOIN conversation_heads h ON h.conversation_id=c.conversation_id
		JOIN conversation_metadata m ON m.conversation_id=c.conversation_id
		WHERE h.generation=(SELECT max(generation) FROM conversation_heads WHERE conversation_id=c.conversation_id)
	)
	SELECT conversation_id,standing_agent_id,head_id,generation,title,metadata_revision,
		root_conversation_id,parent_conversation_id,branch_head_id,created_at
	FROM catalog_rows
	WHERE (?='' OR created_sort_key<? OR (created_sort_key=? AND conversation_id<?))
	ORDER BY created_sort_key DESC,conversation_id DESC LIMIT ?`, query.Cursor, cursorSortKey, cursorSortKey, string(cursor.ConversationID), limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var last conversationCursor
	for rows.Next() {
		var entry seam.ConversationCatalogEntry
		var parent, branch sql.NullString
		var createdAt string
		if err = rows.Scan(&entry.ConversationID, &entry.StandingAgentID, &entry.HeadID, &entry.Generation,
			&entry.Title, &entry.MetadataRevision, &entry.RootConversationID, &parent, &branch, &createdAt); err != nil {
			return out, err
		}
		entry.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
		if err != nil {
			return out, fmt.Errorf("conversation: invalid catalog timestamp for %s: %w", entry.ConversationID, err)
		}
		if parent.Valid {
			id := seam.OpaqueID(parent.String)
			entry.ParentConversationID = &id
		}
		if branch.Valid {
			id := seam.OpaqueID(branch.String)
			entry.BranchHeadID = &id
		}
		entry.IsCurrentMain = entry.ConversationID == out.StandingRoute.Target.ConversationID
		_, entry.SpawnedChild = spawnedChildren[entry.ConversationID]
		entry.IsCurrentAgentMain, err = agentMainTx(ctx, tx, entry.StandingAgentID, entry.ConversationID)
		if err != nil {
			return out, err
		}
		if len(out.Conversations) == limit {
			body, marshalErr := json.Marshal(last)
			if marshalErr != nil {
				return out, marshalErr
			}
			next := base64.RawURLEncoding.EncodeToString(body)
			out.NextCursor = &next
			break
		}
		out.Conversations = append(out.Conversations, entry)
		last = conversationCursor{Revision: out.Revision, CreatedAt: createdAt, ConversationID: entry.ConversationID}
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	s.log.Info("conversation: catalog snapshot", "module", "conversation", "catalog_revision", out.Revision,
		"standing_route_id", out.StandingRoute.RouteID, "route_revision", out.StandingRoute.Revision,
		"main_conversation_id", out.StandingRoute.Target.ConversationID,
		"rows", len(out.Conversations), "has_next", out.NextCursor != nil, "limit", limit)
	return out, nil
}
