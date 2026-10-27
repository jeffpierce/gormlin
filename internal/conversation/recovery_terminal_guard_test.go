package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A reconciled original operation may be replayed exactly, but a new result,
// error, receipt, or completed commit must not create competing evidence.
func TestReconciledOriginalRejectsLateWrites(t *testing.T) {
	ctx := context.Background()
	l, err := homes.Open(filepath.Dir(filepath.Join(t.TempDir(), "guard.db")), nil)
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
	endpoint, err := s.OpenEndpoint(ctx, "guard-owner")
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := s.ResumeConversation(ctx, seam.ResumeConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "guard-open", Endpoint: endpoint},
		ConversationID:     route.Target.ConversationID,
	})
	if err != nil {
		t.Fatal(err)
	}
	attachment := seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: resumed.Attachment.AttachmentID,
		AttachmentRevision: resumed.Attachment.Revision, ConversationID: route.Target.ConversationID}
	stamp := time.Now().UTC()
	input := seam.TextContent("late original input")
	cmd := seam.SendCommand{CommandID: "guard-command", StandingAgentID: route.Target.StandingAgentID,
		ConversationID: route.Target.ConversationID, ConversationHeadID: route.Target.HeadID,
		ExpectedConversationGeneration: route.Target.Generation, MessageID: "guard-message", Input: input,
		Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: attachment}}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: "guard-op", CreatedAt: stamp},
		Input: &input, CommandID: cmd.CommandID, ConversationID: cmd.ConversationID, State: seam.AcceptanceAccepted}
	if err := s.BeginDispatch(ctx, cmd, accepted); err != nil {
		t.Fatal(err)
	}
	page, err := s.ReadFrames(ctx, attachment, 0, 10)
	if err != nil || len(page.Frames) != 1 || page.Frames[0].EventKey != "accepted" {
		t.Fatalf("accepted frame=%+v err=%v", page.Frames, err)
	}
	existing := page.Frames[0]
	typed := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Message: "late"}
	for _, state := range []string{"recovered_completed", "abandoned_terminal"} {
		setDispatchState(t, l, string(accepted.OperationID), state)
		before := guardRows(t, l, route.Target.ConversationID, accepted.OperationID)

		replayed, err := s.AppendFrame(ctx, existing)
		if err != nil || replayed.FrameID != existing.FrameID {
			t.Fatalf("exact frame retry state=%s frame=%+v err=%v", state, replayed, err)
		}

		errorEvent := seam.ErrorEvent{Envelope: seam.Envelope{SchemaVersion: seam.SchemaErrorEvent, OperationID: accepted.OperationID, CreatedAt: stamp},
			MessageID: cmd.MessageID, Error: typed}
		errorPayload, _ := json.Marshal(errorEvent)
		if _, err = s.AppendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID},
			OperationID: accepted.OperationID, SchemaVersion: seam.SchemaErrorEvent, EventKey: "error", Payload: errorPayload, CreatedAt: stamp}); !isGuardConflict(err) {
			t.Fatalf("new error frame state=%s err=%v, want reconciliation conflict", state, err)
		}
		result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: accepted.OperationID,
			CreatedAt: stamp, Causal: seam.Causal{ConversationID: cmd.ConversationID, MessageID: cmd.MessageID}},
			ConversationID: cmd.ConversationID, MessageID: cmd.MessageID, Outcome: seam.OutcomeFailed, ReceiptID: "late-receipt", Error: &typed}
		receipt := seam.Receipt{Envelope: seam.Envelope{SchemaVersion: seam.SchemaReceipt, OperationID: accepted.OperationID,
			CreatedAt: stamp, Causal: seam.Causal{ConversationID: cmd.ConversationID, MessageID: cmd.MessageID}},
			ReceiptID: "late-receipt", CommandID: cmd.CommandID, Outcome: seam.OutcomeFailed, Error: &typed}
		if err = s.RecordTerminal(ctx, receipt, result); !isGuardConflict(err) {
			t.Fatalf("late receipt state=%s err=%v, want reconciliation conflict", state, err)
		}
		completed := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: accepted.OperationID,
			CreatedAt: stamp, Causal: seam.Causal{ConversationID: cmd.ConversationID, MessageID: cmd.MessageID}},
			ConversationID: cmd.ConversationID, MessageID: cmd.MessageID, Outcome: seam.OutcomeCompleted, ReceiptID: "late-completed"}
		completedReceipt := seam.Receipt{Envelope: seam.Envelope{SchemaVersion: seam.SchemaReceipt, OperationID: accepted.OperationID,
			CreatedAt: stamp, Causal: seam.Causal{ConversationID: cmd.ConversationID, MessageID: cmd.MessageID}},
			ReceiptID: "late-completed", CommandID: cmd.CommandID, Outcome: seam.OutcomeCompleted}
		if _, err = s.CommitCompleted(ctx, completed, completedReceipt, input); !isGuardConflict(err) {
			t.Fatalf("late completed commit state=%s err=%v, want reconciliation conflict", state, err)
		}
		if after := guardRows(t, l, route.Target.ConversationID, accepted.OperationID); after != before {
			t.Fatalf("state=%s late writes changed durable rows\nbefore=%s\nafter=%s", state, before, after)
		}
	}
}

func setDispatchState(t *testing.T, l *homes.Homes, operationID, state string) {
	t.Helper()
	tx, err := l.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(context.Background(), `UPDATE dispatch_intents SET state=?,active=0 WHERE operation_id=?`, state, operationID); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func isGuardConflict(err error) bool {
	var typed seam.TypedError
	return err != nil && errors.As(err, &typed) && typed.Code == seam.CodeConversationActionConflict
}

func guardRows(t *testing.T, l *homes.Homes, conversationID, operationID seam.OpaqueID) string {
	t.Helper()
	tx, err := l.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	queries := []struct {
		name, query string
		arg         string
	}{
		{"heads", `SELECT * FROM conversation_heads WHERE conversation_id=? ORDER BY rowid`, string(conversationID)},
		{"operations", `SELECT * FROM operations WHERE operation_id=? ORDER BY rowid`, string(operationID)},
		{"receipts", `SELECT * FROM receipts WHERE operation_id=? ORDER BY rowid`, string(operationID)},
		{"frames", `SELECT * FROM conversation_frames WHERE operation_id=? ORDER BY rowid`, string(operationID)},
		{"intents", `SELECT * FROM dispatch_intents WHERE operation_id=? ORDER BY rowid`, string(operationID)},
	}
	var snapshot []any
	for _, item := range queries {
		rows, err := tx.Query(context.Background(), item.query, item.arg)
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values, pointers := make([]any, len(columns)), make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			snapshot = append(snapshot, []any{item.name, values})
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	body, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(body))
}
