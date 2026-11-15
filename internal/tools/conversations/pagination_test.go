package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type pagedCatalog struct {
	seam.ConversationCatalogStore
	seam.ConversationArchiveStore
}

func (*pagedCatalog) QueryConversations(_ context.Context, q seam.ConversationCatalogQuery) (seam.ConversationCatalog, error) {
	start := 0
	if q.Cursor != "" {
		var err error
		start, err = strconv.Atoi(q.Cursor)
		if err != nil {
			return seam.ConversationCatalog{}, errors.New("cursor_invalid: restart listing")
		}
	}
	out := seam.ConversationCatalog{}
	for i := start; i < 205 && len(out.Conversations) < q.Limit; i++ {
		out.Conversations = append(out.Conversations, seam.ConversationCatalogEntry{ConversationCoordinate: seam.ConversationCoordinate{ConversationID: seam.OpaqueID(fmt.Sprint(i))}})
	}
	if start+len(out.Conversations) < 205 {
		next := strconv.Itoa(start + len(out.Conversations))
		out.NextCursor = &next
	}
	return out, nil
}
func TestInventoryConversationPagination(t *testing.T) {
	ctx := context.Background()
	catalog := &pagedCatalog{}
	handler := Handler(Config{Lifetime: ctx, Catalog: catalog, Archive: catalog})
	cursor := ""
	seen := map[seam.OpaqueID]bool{}
	for {
		raw, _ := json.Marshal(request{Action: "list", Cursor: cursor})
		result, err := handler(ctx, tools.ToolCall{Arguments: raw})
		if err != nil || result.IsError {
			t.Fatalf("list: %v %s", err, result.Content)
		}
		var page listReply
		if err := json.Unmarshal([]byte(result.Content), &page); err != nil {
			t.Fatal(err)
		}
		for _, row := range page.Conversations {
			if seen[row.ConversationID] {
				t.Fatal("duplicate", row.ConversationID)
			}
			seen[row.ConversationID] = true
		}
		if !page.More {
			if page.NextCursor != nil {
				t.Fatal("terminal cursor")
			}
			break
		}
		if page.NextCursor == nil || *page.NextCursor == cursor {
			t.Fatal("missing continuation")
		}
		cursor = *page.NextCursor
	}
	if len(seen) != 205 {
		t.Fatalf("reached %d", len(seen))
	}
	result, _ := handler(ctx, tools.ToolCall{Arguments: json.RawMessage(`{"action":"list","cursor":"invalid"}`)})
	if !result.IsError {
		t.Fatal("invalid cursor was hidden")
	}
}

type archivePageProbe struct {
	*pagedCatalog
	cursor string
}

func (a *archivePageProbe) ListArchivedConversationPage(_ context.Context, cursor string) (seam.ArchivedConversationList, error) {
	a.cursor = cursor
	if cursor == "active-cursor" {
		return seam.ArchivedConversationList{}, errors.New("invalid archive cursor")
	}
	return seam.ArchivedConversationList{Conversations: []seam.ArchivedConversation{{ConversationID: "archived-101"}}, Truncated: true, NextCursor: "archive-next"}, nil
}
func TestInventorySharedArchiveCursor(t *testing.T) {
	if strings.Count(string(Definition().InputSchema), `"cursor":`) != 1 {
		t.Fatal("duplicate cursor schema")
	}
	var schema map[string]any
	if err := json.Unmarshal(Definition().InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a := &archivePageProbe{pagedCatalog: &pagedCatalog{}}
	handler := Handler(Config{Lifetime: ctx, Catalog: a, Archive: a})
	result, err := handler(ctx, tools.ToolCall{Arguments: json.RawMessage(`{"action":"archived","cursor":"archive-page"}`)})
	if err != nil || result.IsError || a.cursor != "archive-page" || !strings.Contains(result.Content, `"next_cursor":"archive-next"`) {
		t.Fatalf("archive continuation: %v %+v", err, result)
	}
	result, _ = handler(ctx, tools.ToolCall{Arguments: json.RawMessage(`{"action":"archived","cursor":"active-cursor"}`)})
	if !result.IsError || !strings.Contains(result.Content, "invalid archive cursor") {
		t.Fatal("archive cursor error lost")
	}
}
