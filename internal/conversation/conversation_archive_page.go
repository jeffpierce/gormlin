package conversation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const archivePageSize = 100

// ListArchivedConversationPage sorts all retained entries before applying a
// keyset cursor. A cursor from an earlier list is answered from the archive as
// it is now, starting after the cursor's position (its updated time and
// conversation id); the catalog revision it carries is not compared.
func (s *Store) ListArchivedConversationPage(ctx context.Context, raw string) (out seam.ArchivedConversationList, err error) {
	out.Conversations = []seam.ArchivedConversation{}
	hub.action.Lock()
	defer hub.action.Unlock()
	cursor, err := parseConversationCursor(raw)
	if err != nil {
		return out, err
	}
	revision := hub.catalogRevision()
	if raw != "" && cursor.Revision != revision {
		s.log.Debug("conversation: archive page continues on the current archive", "module", "conversation",
			"cursor_revision", cursor.Revision, "catalog_revision", revision, "decision", "page_after_cursor_position",
			"cause", "archive_changed_since_cursor")
	}
	files, err := s.archiveFiles()
	if err != nil {
		return out, err
	}
	view, err := files.archiveView()
	if err != nil {
		return out, err
	}
	ids, err := view.ConversationIDs(ctx)
	if err != nil {
		return out, err
	}
	rows := make([]conversationFacts, 0, len(ids))
	for _, id := range ids {
		facts, err := conversationFactsFrom(ctx, view, seam.OpaqueID(id))
		if err != nil {
			return out, fmt.Errorf("read archived conversation %s: %w", id, err)
		}
		rows = append(rows, facts)
	}
	sort.Slice(rows, func(i, j int) bool { return newer(rows[i], rows[j]) })
	if raw != "" {
		t, _ := time.Parse(time.RFC3339Nano, cursor.UpdatedAt)
		n := 0
		for n < len(rows) && (rows[n].UpdatedAt.After(t) || (rows[n].UpdatedAt.Equal(t) && rows[n].ConversationID >= cursor.ConversationID)) {
			n++
		}
		rows = rows[n:]
	}
	if len(rows) > archivePageSize {
		rows = rows[:archivePageSize]
		last := rows[len(rows)-1]
		b, _ := json.Marshal(conversationCursor{Revision: revision, UpdatedAt: last.UpdatedAt.UTC().Format(time.RFC3339Nano), ConversationID: last.ConversationID})
		out.NextCursor = base64.RawURLEncoding.EncodeToString(b)
		out.Truncated = true
	}
	for _, f := range rows {
		out.Conversations = append(out.Conversations, seam.ArchivedConversation{ConversationID: f.ConversationID, StandingAgentID: f.StandingAgentID, Title: f.Title, Kind: conversationKind(ctx, f), Generation: f.Generation, CreatedAt: f.CreatedAt.UTC().Format(time.RFC3339Nano)})
	}
	return out, nil
}
