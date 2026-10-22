package dag

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestJobsRetryRejectsHistoricalSourceAgainstLiveSuccessor(t *testing.T) {
	ctx := context.Background()
	f := newRetryDAGFixture(t)
	first := f.first(t)
	f.successor(t, first)
	historical := first.capture(t, first.first)
	tx, err := f.l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = retrySelectedInvocationTx(ctx, f.c, tx, f.attempt.WorkOriginID, historical); err == nil {
		t.Fatal("historical completed closeout qualified as current retry source")
	}
}

// These controlled dispatch/provider rows exercise only the settlement consumer
// after source qualification. They do not claim an actual native recovery or
// dead-owner event; C6's separate canonical source validators are unchanged.
func TestJobsRetrySuccessorRecoveryAndUnknownSettlement(t *testing.T) {
	for _, kind := range []string{"recovery_retirement", "native_local_abandon", "ordinary_local_abandon"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			f := newRetryDAGFixture(t)
			next := f.successor(t, f.first(t))
			state := "abandoned_unknown"
			outcome := seam.OutcomeUncertain
			if kind == "recovery_retirement" {
				state, outcome = "abandoned_terminal", seam.OutcomeCancelled
			}
			tx, err := f.l.BeginWrite(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			setRetryRecoveryState(t, tx, next.first, state)
			obs := seam.ChildResultObservation{ChildWorkOriginID: f.attempt.WorkOriginID, Producer: next.identity, InvocationID: "",
				Source: seam.ChildResultSource{Kind: kind, OperationID: next.first.OperationID, ReceiptID: seam.NewOpaqueID()}, Outcome: outcome}
			selected, err := retrySelectedInvocationTx(ctx, f.c, tx, f.attempt.WorkOriginID, obs)
			if err != nil || selected.Invocation.Sequence != 2 {
				t.Fatalf("latest selected source: %+v %v", selected, err)
			}
			switch kind {
			case "recovery_retirement":
				err = retryInvocationSettledTx(ctx, tx, obs, selected)
			case "native_local_abandon":
				err = nativeAbandonRetrySettledTx(ctx, tx, selected)
			case "ordinary_local_abandon":
				err = ordinaryRetrySettledTx(ctx, tx, selected)
			}
			if err != nil {
				t.Fatalf("settled successor used original invocation: %v", err)
			}
			if kind != "recovery_retirement" {
				cmd := f.retryCommand()
				cmd.ExpectedSourceOperationID, cmd.AcknowledgeUnknownOutcome = obs.Source.OperationID, true
				if kind == "native_local_abandon" {
					cmd.NativeAbandonReceiptID = seam.NewOpaqueID() // Deliberately not the exact source receipt.
					err = f.d.qualifyNativeRetry(ctx, tx, cmd, string(f.attempt.WorkOriginID), obs, selected)
					cmd.AcknowledgeUnknownOutcome = false
					if validateNativeRetryShape(cmd) == nil {
						t.Fatal("native unknown retry omitted acknowledgement")
					}
				} else {
					cmd.OrphanReleaseReceiptID = seam.NewOpaqueID()
					err = f.d.qualifyOrdinaryRetry(ctx, tx, cmd, string(f.attempt.WorkOriginID), obs, selected)
					cmd.AcknowledgeUnknownOutcome = false
					if validateOrdinaryRetryShape(cmd) == nil {
						t.Fatal("ordinary unknown retry omitted acknowledgement")
					}
				}
				if err == nil {
					t.Fatal("unknown retry accepted a different source receipt")
				}
			}
		})
	}
}

func setRetryRecoveryState(t *testing.T, tx *ledger.WriteTx, a seam.Accepted, state string) {
	t.Helper()
	ctx := context.Background()
	if _, err := tx.Exec(ctx, `UPDATE dispatch_intents SET active=0,state=? WHERE operation_id=?`, state, a.OperationID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO provider_attempts(operation_id,conversation_id,accepted_head,decision_json,session_json,state,created_at,command_json,authority_json)
 VALUES(?,?,?,'{}','{}',?,?,'{}','{}')`, a.OperationID, a.ConversationID, a.ConversationHeadID, state, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
}
