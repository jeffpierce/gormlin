package conversation

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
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

// newer reports whether a sorts before b in the catalog's newest-first order.
func newer(a, b conversationFacts) bool {
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	return a.ConversationID > b.ConversationID
}

// QueryConversations joins the standing route and every conversation's
// transcript facts. The cursor is a keyset coordinate within one in-process
// catalog revision; a changed revision refuses the page.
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
	out.Revision = hub.catalogRevision()
	if query.Cursor != "" && cursor.Revision != out.Revision {
		s.log.Info("conversation: catalog page refused", "module", "conversation", "reason", "catalog_revision_changed",
			"expected_revision", cursor.Revision, "catalog_revision", out.Revision)
		return out, catalogError(seam.CodeCatalogStale, "catalog_revision_changed", "The catalog changed; refresh from the first page.")
	}
	out.StandingRoute, err = routeTx(ctx, nil)
	if errors.Is(err, sql.ErrNoRows) {
		return out, catalogError(seam.CodeStandingRouteStale, "route_not_initialized", "The standing route has not been initialized.")
	}
	if err != nil {
		return out, err
	}
	all, err := listConversationFacts(ctx)
	if err != nil {
		return out, err
	}
	sort.Slice(all, func(i, j int) bool { return newer(all[i], all[j]) })
	start := 0
	if query.Cursor != "" {
		start = -1
		for i, f := range all {
			if f.ConversationID == cursor.ConversationID && f.CreatedAt.UTC().Format(time.RFC3339Nano) == cursor.CreatedAt {
				start = i + 1
				break
			}
		}
		if start < 0 {
			return out, catalogError(seam.CodeCatalogStale, "cursor_anchor_missing", "The catalog cursor no longer names an exact row; refresh the catalog.")
		}
	}
	spawned, err := spawnedChildConversationIDsTx(ctx, nil)
	if err != nil {
		return out, err
	}
	for i := start; i < len(all); i++ {
		f := all[i]
		if len(out.Conversations) == limit {
			last := out.Conversations[len(out.Conversations)-1]
			body, marshalErr := json.Marshal(conversationCursor{Revision: out.Revision,
				CreatedAt: last.CreatedAt.UTC().Format(time.RFC3339Nano), ConversationID: last.ConversationID})
			if marshalErr != nil {
				return out, marshalErr
			}
			next := base64.RawURLEncoding.EncodeToString(body)
			out.NextCursor = &next
			break
		}
		entry := seam.ConversationCatalogEntry{
			ConversationCoordinate: seam.ConversationCoordinate{ConversationID: f.ConversationID,
				StandingAgentID: f.StandingAgentID, HeadID: f.HeadID, Generation: f.Generation},
			Title: f.Title, MetadataRevision: f.MetadataRevision, RootConversationID: f.Root,
			ParentConversationID: f.Parent, BranchHeadID: f.BranchHead, CreatedAt: f.CreatedAt}
		entry.IsCurrentMain = entry.ConversationID == out.StandingRoute.Target.ConversationID
		_, entry.SpawnedChild = spawned[entry.ConversationID]
		entry.IsCurrentAgentMain, err = agentMainTx(ctx, nil, entry.StandingAgentID, entry.ConversationID)
		if err != nil {
			return out, err
		}
		out.Conversations = append(out.Conversations, entry)
	}
	s.log.Info("conversation: catalog snapshot", "module", "conversation", "catalog_revision", out.Revision,
		"standing_route_id", out.StandingRoute.RouteID, "route_revision", out.StandingRoute.Revision,
		"main_conversation_id", out.StandingRoute.Target.ConversationID,
		"rows", len(out.Conversations), "has_next", out.NextCursor != nil, "limit", limit)
	return out, nil
}
