package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The retirement replay fence is deliberately tested through LoadRecoveryAction:
// the caller must get the durable answer before it reads current conversation
// state, and a new-format request may not be repurposed under one command ID.
func TestRecoveryRetirementReplayUsesExactRequestAndLegacyNarrowCompatibility(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "recovery-replay.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	c, err := s.EnsureStandingMain(ctx)
	if err != nil {
		t.Fatal(err)
	}

	newRequest := seam.RecoveryContinueRequest{CommandID: "retire-command", ConversationID: c.ConversationID, ExpectedHeadID: c.HeadID, ExpectedGeneration: c.Generation, AttemptOperationID: "retire-operation", ObservationID: "requested-inspection"}
	newObservation := seam.RecoveryObservation{ThreadID: "thread", TurnID: "turn", TipTurnID: "turn", State: "interrupted", ThreadStatus: "idle", CredentialSource: "saved-profile", Qualified: true, CompletedAt: ptrInt64(1789841932)}
	newReply := seam.RecoveryContinueReply{CommandID: newRequest.CommandID, RecoveryEventID: "retire-event", Outcome: "continued_saved", ConversationID: c.ConversationID, HeadID: c.HeadID, Generation: c.Generation, Attempt: seam.RecoveryAttemptView{AttemptOperationID: newRequest.AttemptOperationID, ObservationID: "fresh-inspection"}}
	newReceipt := &recoveryRetirementReceipt{SchemaVersion: recoveryRetirementSchema, ReceiptID: "retirement-receipt", RecoveryEventID: newReply.RecoveryEventID, Request: newRequest, QualifiedObservationID: "fresh-inspection", CreatedAt: time.Now().UTC(), Outcome: seam.OutcomeCancelled}
	insertRecoveryReplayFixture(t, l, newRequest, newObservation, newReply, newReceipt)

	mutateRecoveryHead(t, l, c.ConversationID, "changed-head", c.Generation+1)
	replayed, err := s.LoadRecoveryAction(ctx, newRequest)
	if err != nil || replayed == nil || replayed.RecoveryEventID != newReply.RecoveryEventID {
		t.Fatalf("exact new-format replay after head mutation: reply=%+v err=%v", replayed, err)
	}
	for name, changed := range map[string]seam.RecoveryContinueRequest{
		"observation": func() seam.RecoveryContinueRequest { r := newRequest; r.ObservationID = "other-inspection"; return r }(),
		"head":        func() seam.RecoveryContinueRequest { r := newRequest; r.ExpectedHeadID = "other-head"; return r }(),
		"generation":  func() seam.RecoveryContinueRequest { r := newRequest; r.ExpectedGeneration++; return r }(),
		"operation": func() seam.RecoveryContinueRequest {
			r := newRequest
			r.AttemptOperationID = "other-operation"
			return r
		}(),
		"conversation": func() seam.RecoveryContinueRequest {
			r := newRequest
			r.ConversationID = "other-conversation"
			return r
		}(),
	} {
		if _, err := s.LoadRecoveryAction(ctx, changed); !isRecoveryReplayConflict(err) {
			t.Fatalf("changed %s request err=%v, want typed identity conflict", name, err)
		}
	}

	legacyRequest := seam.RecoveryContinueRequest{CommandID: "legacy-command", ConversationID: c.ConversationID, ExpectedHeadID: "legacy-request-head", ExpectedGeneration: 4, AttemptOperationID: "legacy-operation", ObservationID: "legacy-request-observation"}
	legacyObservation := seam.RecoveryObservation{ThreadID: "legacy-thread", TurnID: "legacy-turn", TipTurnID: "legacy-turn", State: "failed", ThreadStatus: "idle", CredentialSource: "saved-profile", Qualified: true, CompletedAt: ptrInt64(1789841932)}
	legacyReply := seam.RecoveryContinueReply{CommandID: legacyRequest.CommandID, RecoveryEventID: "legacy-event", Outcome: "continued_saved", ConversationID: c.ConversationID, HeadID: legacyRequest.ExpectedHeadID, Generation: legacyRequest.ExpectedGeneration, Attempt: seam.RecoveryAttemptView{AttemptOperationID: legacyRequest.AttemptOperationID, ObservationID: "legacy-saved-observation"}}
	insertRecoveryReplayFixture(t, l, legacyRequest, legacyObservation, legacyReply, nil)
	legacyRequest.ExpectedHeadID, legacyRequest.ExpectedGeneration, legacyRequest.ObservationID = "fresh-head", 99, "fresh-observation"
	legacy, err := s.LoadRecoveryAction(ctx, legacyRequest)
	if err != nil || legacy == nil || legacy.RecoveryEventID != legacyReply.RecoveryEventID {
		t.Fatalf("legacy conv/op replay was not preserved: reply=%+v err=%v", legacy, err)
	}
	assertLegacyObservationHasNoRetirement(t, l, legacyReply.RecoveryEventID)
}

func insertRecoveryReplayFixture(t *testing.T, l *ledger.Ledger, request seam.RecoveryContinueRequest, observation seam.RecoveryObservation, reply seam.RecoveryContinueReply, retirement *recoveryRetirementReceipt) {
	t.Helper()
	ctx := context.Background()
	rawObservation, err := json.Marshal(observation)
	if retirement != nil {
		rawObservation, err = marshalRecoveryRetirementObservation(observation, retirement)
	}
	if err != nil {
		t.Fatal(err)
	}
	rawReply, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO provider_attempts(operation_id,conversation_id,accepted_head,decision_json,session_json,state,created_at,command_json,authority_json) VALUES(?,?,?,?,?,'abandoned_terminal',?,?,?)`, string(request.AttemptOperationID), string(request.ConversationID), string(request.ExpectedHeadID), `{}`, `{}`, time.Now().UTC().Format(time.RFC3339Nano), `{}`, `{}`)
	if err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO provider_recovery_events(event_id,operation_id,conversation_id,head_id,generation,event_kind,observation_json,created_at,action_command_id,result_json) VALUES(?,?,?,?,?,'continue_saved',?,?,?,?)`, string(reply.RecoveryEventID), string(request.AttemptOperationID), string(request.ConversationID), string(reply.HeadID), reply.Generation, string(rawObservation), time.Now().UTC().Format(time.RFC3339Nano), string(request.CommandID), string(rawReply))
	}
	if err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func mutateRecoveryHead(t *testing.T, l *ledger.Ledger, conversationID seam.OpaqueID, headID seam.OpaqueID, generation int) {
	t.Helper()
	tx, err := l.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(context.Background(), `UPDATE conversation_heads SET head_id=?,generation=? WHERE conversation_id=?`, string(headID), generation, string(conversationID)); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func assertLegacyObservationHasNoRetirement(t *testing.T, l *ledger.Ledger, eventID seam.OpaqueID) {
	t.Helper()
	tx, err := l.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var raw string
	if err = tx.QueryRow(context.Background(), `SELECT observation_json FROM provider_recovery_events WHERE event_id=?`, string(eventID)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	_, retirement, err := decodeRecoveryRetirementObservation(raw)
	if err != nil {
		t.Fatal(err)
	}
	if retirement != nil {
		t.Fatal("legacy recovery replay fabricated retirement metadata")
	}
}

func isRecoveryReplayConflict(err error) bool {
	var typed seam.TypedError
	return err != nil && errors.As(err, &typed) && typed.Code == seam.CodeConversationActionConflict
}

func ptrInt64(value int64) *int64 { return &value }
