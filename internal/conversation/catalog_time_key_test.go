package conversation

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCatalogPagesNormalizeTimestampPrecisionAndTieBreakByID(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "catalog-time.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := s.OpenEndpoint(ctx, "catalog-time-host")
	if err != nil {
		t.Fatal(err)
	}
	owner := func(id seam.OpaqueID) seam.CatalogActionOwner {
		return seam.CatalogActionOwner{CommandID: id, Endpoint: endpoint}
	}
	create := func(id, title string, revision int64) seam.ConversationMutation {
		t.Helper()
		mutation, createErr := s.NewConversation(ctx, seam.NewConversationCommand{
			CatalogActionOwner: owner(seam.OpaqueID(id)), StandingRouteID: route.RouteID,
			ExpectedRouteRevision: revision, Title: title,
		})
		if createErr != nil {
			t.Fatal(createErr)
		}
		return mutation
	}
	alpha := create("catalog-alpha", "Alpha", route.Revision)
	beta := create("catalog-beta", "Beta", alpha.StandingRoute.Revision)
	gamma := create("catalog-gamma", "Gamma", beta.StandingRoute.Revision)

	// These timestamps are deliberately variable-width like RFC3339Nano output.
	// Alpha is older than Beta by 900 ns; Main and Gamma tie exactly.
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for id, stamp := range map[seam.OpaqueID]string{
		route.Target.ConversationID:       "2026-10-15T07:26:33.400000Z",
		gamma.Conversation.ConversationID: "2026-10-15T07:26:33.400000Z",
		alpha.Conversation.ConversationID: "2026-10-15T07:26:33.495855Z",
		beta.Conversation.ConversationID:  "2026-10-15T07:26:33.4958559Z",
	} {
		if _, err = tx.Exec(ctx, `UPDATE conversations SET created_at=? WHERE conversation_id=?`, stamp, string(id)); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	tieFirst, tieSecond := route.Target.ConversationID, gamma.Conversation.ConversationID
	if tieSecond > tieFirst {
		tieFirst, tieSecond = tieSecond, tieFirst
	}
	expected := []seam.OpaqueID{beta.Conversation.ConversationID, alpha.Conversation.ConversationID, tieFirst, tieSecond}

	var paged []seam.OpaqueID
	cursor := ""
	for len(paged) < len(expected) {
		page, pageErr := s.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 1, Cursor: cursor})
		if pageErr != nil {
			t.Fatal(pageErr)
		}
		if len(page.Conversations) != 1 {
			t.Fatalf("page returned %d rows, want 1", len(page.Conversations))
		}
		paged = append(paged, page.Conversations[0].ConversationID)
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if len(paged) != len(expected) {
		t.Fatalf("paged catalog returned %v, want %v", paged, expected)
	}
	for index := range expected {
		if paged[index] != expected[index] {
			t.Fatalf("paged catalog order %v, want %v", paged, expected)
		}
	}
}
