package goals

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func historyTestStore(t *testing.T) *Store {
	t.Helper()
	s := currentReadStore(t)
	tx, err := s.ledger.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, statement := range RecoveryMigration().SQL {
		if _, err := tx.Exec(context.Background(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	seedCurrentReadGoal(t, s, "history-goal", seam.GoalStopped, "predecessor")
	return s
}

func historyExec(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	tx, err := s.ledger.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func historyReceipt(t *testing.T, s *Store, id string) {
	t.Helper()
	raw, _ := json.Marshal(seam.GoalReceipt{ReceiptID: seam.OpaqueID(id), CommandID: seam.OpaqueID(id), GoalID: "history-goal", Revision: 7, Action: seam.GoalStop})
	historyExec(t, s, `INSERT INTO goal_commands(command_id,digest,goal_id,receipt_id,receipt_json,created_at) VALUES(?,'digest','history-goal',?,?,'2026-10-17T00:00:00Z')`, id, id, string(raw))
}

func historyQuery(section seam.GoalHistorySection, bytes int) seam.GoalReadQuery {
	return seam.GoalReadQuery{GoalID: "history-goal", PrincipalID: "principal", StandingAgentID: "agent", Projection: seam.GoalReadDetail,
		History: &seam.GoalHistoryReadQuery{Section: section, MaxBytes: bytes, Limit: 2}}
}

func historyRead(t *testing.T, s *Store, q seam.GoalReadQuery) seam.GoalReadReply {
	t.Helper()
	page, err := s.ReadGoal(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(page)
	if err != nil || len(raw) > q.History.MaxBytes || len(page.Goals) != 0 {
		t.Fatalf("history reply exceeded its actual byte budget or duplicated outer goal payload: %d bytes, %v", len(raw), err)
	}
	if page.History.GoalID != q.GoalID || page.History.GoalRevision != 7 || page.History.GoalState != seam.GoalStopped {
		t.Fatal("history page lost exact current goal identity/state/revision")
	}
	return page
}
