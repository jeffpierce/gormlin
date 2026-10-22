package conversation

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCatalogRenameAndNewestFirstPages(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "catalog.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err := l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := s.OpenEndpoint(ctx, "rename-host")
	if err != nil {
		t.Fatal(err)
	}
	owner := func(id seam.OpaqueID) seam.CatalogActionOwner {
		return seam.CatalogActionOwner{CommandID: id, Endpoint: endpoint}
	}
	first, err := s.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: owner("new-first"), StandingRouteID: route.RouteID, ExpectedRouteRevision: route.Revision, Title: "First"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: owner("new-second"), StandingRouteID: route.RouteID, ExpectedRouteRevision: first.StandingRoute.Revision, Title: "Second"})
	if err != nil {
		t.Fatal(err)
	}
	// Use distinct, fixed timestamps so this test checks newest-first semantics
	// without depending on clock resolution or random-ID tie-breaking.
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for id, stamp := range map[seam.OpaqueID]string{
		route.Target.ConversationID:        "2026-10-15T07:26:33.000000000Z",
		first.Conversation.ConversationID:  "2026-10-15T07:26:33.000000001Z",
		second.Conversation.ConversationID: "2026-10-15T07:26:33.000000002Z",
	} {
		if _, err = tx.Exec(ctx, `UPDATE conversations SET created_at=? WHERE conversation_id=?`, stamp, string(id)); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	page, err := s.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 1})
	if err != nil || len(page.Conversations) != 1 || page.NextCursor == nil || page.Conversations[0].ConversationID != second.Conversation.ConversationID {
		t.Fatalf("first catalog page must be newest: %+v, %v; creation stamps: %s", page, err, creationStampDiagnostics(t, l, first.Conversation.ConversationID, second.Conversation.ConversationID))
	}
	next, err := s.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 1, Cursor: *page.NextCursor})
	if err != nil || len(next.Conversations) != 1 || next.Conversations[0].ConversationID != first.Conversation.ConversationID {
		t.Fatalf("second catalog page must continue older: %+v, %v", next, err)
	}
	command := seam.RenameConversationCommand{CatalogActionOwner: owner("rename-first"), ConversationID: first.Conversation.ConversationID, ExpectedMetadataRevision: next.Conversations[0].MetadataRevision, Title: "My research chat"}
	renamed, err := s.RenameConversation(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Conversation != first.Conversation || renamed.StandingRoute.Target.ConversationID != second.Conversation.ConversationID || renamed.StandingRoute.Revision != second.StandingRoute.Revision {
		t.Fatal("rename changed the head or Main route")
	}
	replayed, err := s.RenameConversation(ctx, command)
	if err != nil || !reflect.DeepEqual(replayed, renamed) {
		t.Fatalf("rename replay changed: %v", err)
	}
	_, err = s.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 1, Cursor: *page.NextCursor})
	assertCatalogCode(t, err, seam.CodeCatalogStale)
	all, err := s.QueryConversations(ctx, seam.ConversationCatalogQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if all.Conversations[0].ConversationID != second.Conversation.ConversationID || all.Conversations[1].Title != "My research chat" || all.Conversations[1].MetadataRevision != command.ExpectedMetadataRevision+1 {
		t.Fatalf("rename not reflected in newest-first catalog: %+v", all.Conversations)
	}
	stale := command
	stale.CommandID, stale.Title = "rename-stale", "Another title"
	staleReceipt, err := s.RenameConversation(ctx, stale)
	if err != nil {
		t.Fatalf("later explicit rename was refused for an old catalog revision: %v", err)
	}
	all, err = s.QueryConversations(ctx, seam.ConversationCatalogQuery{})
	if err != nil || all.Conversations[1].Title != "Another title" || all.Conversations[1].MetadataRevision != command.ExpectedMetadataRevision+2 {
		t.Fatalf("later stale-observation rename did not win: rows=%+v err=%v", all.Conversations, err)
	}
	stale.ExpectedMetadataRevision = all.Conversations[1].MetadataRevision + 20
	replayedStale, err := s.RenameConversation(ctx, stale)
	if err != nil || !reflect.DeepEqual(replayedStale, staleReceipt) {
		t.Fatalf("refreshed observation changed exact rename replay: reply=%+v err=%v", replayedStale, err)
	}
	invalid := command
	invalid.CommandID, invalid.Title = "rename-invalid", "Bad\nTitle"
	_, err = s.RenameConversation(ctx, invalid)
	assertCatalogCode(t, err, seam.CodeProtocolUnqualified)
}

func creationStampDiagnostics(t *testing.T, l *ledger.Ledger, ids ...seam.OpaqueID) string {
	t.Helper()
	tx, err := l.BeginRead(context.Background())
	if err != nil {
		return fmt.Sprintf("read-error=%v", err)
	}
	defer tx.Close()
	var out []string
	for _, id := range ids {
		var raw string
		if err := tx.QueryRow(context.Background(), `SELECT created_at FROM conversations WHERE conversation_id=?`, string(id)).Scan(&raw); err != nil {
			out = append(out, fmt.Sprintf("id=%s raw-error=%v", id, err))
			continue
		}
		parsed, parseErr := time.Parse(time.RFC3339Nano, raw)
		out = append(out, fmt.Sprintf("id=%s raw=%q parsed=%s parse-error=%v", id, raw, parsed.Format(time.RFC3339Nano), parseErr))
	}
	return strings.Join(out, "; ")
}
