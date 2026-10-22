package conversation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSettledUncertainOperationAllowsNextSendWithoutReplayingPriorEffect(t *testing.T) {
	for _, tc := range []struct {
		name       string
		projection string
	}{
		{"known preflight", `{"no_effect_qualified":true,"effect_at":null,"finished_at":"2026-09-24T04:03:57Z"}`},
		{"possible effect", `{"no_effect_qualified":false,"effect_at":"2026-09-24T04:03:57Z","finished_at":"2026-09-24T04:03:58Z"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := makeOrphanFixture(t, false)
			f.store.SetCurrentEndpoint(f.owner.Endpoint)
			f.store.SetDispatchActivityReader(fixedDispatchActivity{active: false})
			ctx := context.Background()
			tx, err := f.ledger.BeginWrite(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			now := time.Now().UTC().Format(time.RFC3339Nano)
			if _, err = tx.Exec(ctx, `UPDATE dispatch_intents SET state='uncertain' WHERE operation_id=?`, f.accepted.OperationID); err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(ctx, `INSERT INTO operations(operation_id,command_id,conversation_id,message_id,state,accepted_at,terminal_at,config_revision)
				VALUES(?,?,?,?,?,?,?,1)`, f.accepted.OperationID, f.command.CommandID, f.command.ConversationID, f.command.MessageID, "uncertain", now, now); err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(ctx, `INSERT INTO receipts(receipt_id,operation_id,receipt_json,outcome,created_at)
				VALUES(?,?,'{}','uncertain',?)`, "receipt-1", f.accepted.OperationID, now); err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(ctx, `INSERT INTO usage_attempts(attempt_id,operation_id,conversation_id,account_id,route_instance_id,model_binding_id,billing_lane_id,admitted_ns,attribution_json,projection_json)
				VALUES(?,?,?,?,?,?,?,?,?,?)`, "attempt-1", f.accepted.OperationID, f.command.ConversationID,
				"account", "route", "model", "lane", time.Now().UTC().UnixNano(), "{}", tc.projection); err != nil {
				t.Fatal(err)
			}
			if err = tx.Commit(); err != nil {
				t.Fatal(err)
			}
			command := f.command
			command.CommandID, command.MessageID = "next-command", "next-message"
			accepted := f.accepted
			accepted.OperationID, accepted.CommandID = "next-operation", command.CommandID
			accepted.CreatedAt = time.Now().UTC()
			err = f.store.BeginDispatch(ctx, command, accepted)
			if err != nil {
				t.Fatalf("settled uncertain operation blocked next send: %v", err)
			}
			read, err := f.ledger.BeginRead(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer read.Close()
			var active int
			var oldState, receiptOutcome string
			if err = read.QueryRow(ctx, `SELECT active,state FROM dispatch_intents WHERE operation_id=?`, f.accepted.OperationID).Scan(&active, &oldState); err != nil {
				t.Fatal(err)
			}
			if err = read.QueryRow(ctx, `SELECT outcome FROM receipts WHERE operation_id=?`, f.accepted.OperationID).Scan(&receiptOutcome); err != nil {
				t.Fatal(err)
			}
			if active != 0 || oldState != "uncertain" || receiptOutcome != "uncertain" {
				t.Fatalf("old outcome was not preserved while settling its reservation: active=%d state=%q receipt=%q", active, oldState, receiptOutcome)
			}
		})
	}
}

func TestBeginDispatchKeepsExplicitlyActiveOperationBusy(t *testing.T) {
	f := makeOrphanFixture(t, false)
	f.store.SetCurrentEndpoint(f.owner.Endpoint)
	f.store.SetDispatchActivityReader(fixedDispatchActivity{active: true})
	command := f.command
	command.CommandID, command.MessageID = "live-next-command", "live-next-message"
	accepted := f.accepted
	accepted.OperationID, accepted.CommandID = "live-next-operation", command.CommandID
	accepted.CreatedAt = time.Now().UTC()
	err := f.store.BeginDispatch(context.Background(), command, accepted)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeConversationBusy {
		t.Fatalf("explicitly active operation was not kept busy: %v", err)
	}
}
