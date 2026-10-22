package goals

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalHistoryCursorPinsSourceWatermarkAndQualifiesScope(t *testing.T) {
	s := historyTestStore(t)
	historyReceipt(t, s, "oldest")
	historyReceipt(t, s, "newest")
	query := historyQuery(seam.GoalHistoryReceipts, 4096)
	query.History.Limit = 1
	first := historyRead(t, s, query).History
	if first.Records[0].RecordID != "newest" || first.NextCursor == "" || first.Complete {
		t.Fatal("first history page did not read newest stable source ID")
	}
	historyReceipt(t, s, "appended-after-watermark")
	query.History.Cursor = first.NextCursor
	second := historyRead(t, s, query).History
	if len(second.Records) != 1 || second.Records[0].RecordID != "oldest" || !second.Complete {
		t.Fatal("append during pagination shifted the captured history set")
	}
	query.History.Section = seam.GoalHistoryProgress
	if _, err := s.ReadGoal(context.Background(), query); err == nil || !strings.Contains(err.Error(), "belongs to section") {
		t.Fatal("history cursor crossed section scope without an actionable cause")
	}
	query.History.Section = ""
	seedCurrentReadGoal(t, s, "different-goal", seam.GoalPaused, "predecessor")
	query.GoalID = "different-goal"
	if _, err := s.ReadGoal(context.Background(), query); err == nil || !strings.Contains(err.Error(), "different goal or caller scope") {
		t.Fatal("history cursor crossed goal scope")
	}
	query.GoalID, query.History.Cursor = "history-goal", encodeCursor("time", "goal")
	if _, err := s.ReadGoal(context.Background(), query); err == nil || !strings.Contains(err.Error(), "not the goal-list cursor") {
		t.Fatal("list cursor was mistaken for a history cursor")
	}
}

func TestGoalHistoryWithoutIDIsExplicitBoundedSelectionCatalog(t *testing.T) {
	s := historyTestStore(t)
	seedCurrentReadGoal(t, s, "other-chat-goal", seam.GoalActive, "other-chat")
	historyReceipt(t, s, "history-not-read")
	historyExec(t, s, `INSERT INTO goal_progress(goal_id,revision,command_id,progress_json,created_at) VALUES('history-goal',7,'history-not-read','invalid history JSON','2026-10-17T00:00:00Z')`)
	query := historyQuery(seam.GoalHistoryAll, 4096)
	query.GoalID, query.ConversationID = "", "current-chat"
	page, err := s.ReadGoal(context.Background(), query)
	if err != nil || page.History.Mode != "catalog" || page.History.Complete || len(page.History.Records) != 0 || len(page.Goals) != 0 || len(page.History.Catalog) != 1 || page.History.Catalog[0].GoalID != "history-goal" || !strings.Contains(page.History.Note, "no history was read") {
		t.Fatalf("detail catalog claimed history or returned the wrong scope: %v", err)
	}
	raw, _ := json.Marshal(page)
	if len(raw) > query.History.MaxBytes || strings.Contains(string(raw), "retained objective") {
		t.Fatal("selection catalog duplicated specifications or exceeded its byte budget")
	}
	for _, section := range seam.GoalHistorySections() {
		if _, err := historySources(section); err != nil {
			t.Fatalf("canonical section has no owner source: %s", section)
		}
	}
}
